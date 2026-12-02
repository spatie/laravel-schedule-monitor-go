// Package schedulemonitor records Laravel Go scheduler history and reports missed completions.
package schedulemonitor

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/queue"
	"go.laravel.com/schedule"

	"github.com/spatie/laravel-schedule-monitor-go/migrations"
)

// Config controls persistence, task policy and Oh Dear delivery.
type Config struct {
	Store         Store
	Migrations    bool
	RetentionDays int
	DateFormat    string
	Grace         time.Duration
	Tasks         map[string]TaskOptions
	OhDear        OhDearConfig
	// PingJob must return the same concrete, serializable job type for every ID.
	PingJob func(int64) any
}

// TaskOptions overrides defaults for the scheduler's final task name.
type TaskOptions struct {
	Ignore      bool
	LocalOnly   bool
	StoreOutput bool
	// Nil uses Config.Grace. A pointer to zero grants no grace.
	Grace *time.Duration
}

// Package installs an app-scoped monitor.
type Package struct{ configure []func(*Config) }

// Monitor owns the final settings and the application's native schedule.
type Monitor struct {
	cfg      Config
	schedule *schedule.Schedule
}

// New applies callbacks after typed environment defaults.
func New(configure ...func(*Config)) *Package { return &Package{configure: configure} }

func (p *Package) Register(app *laravel.Registrar) error {
	env := app.Env()
	cfg := Config{
		Store: DatabaseStore{}, Migrations: true, RetentionDays: 30,
		DateFormat: "2006-01-02 15:04:05", Grace: 5 * time.Minute,
		Tasks: map[string]TaskOptions{}, PingJob: func(id int64) any { return PingOhDearJob{LogID: id} },
		OhDear: OhDearConfig{
			Token: env.String("OH_DEAR_API_TOKEN", ""), MonitorID: env.Int("OH_DEAR_MONITOR_ID", 0),
			APIURL:      env.String("OH_DEAR_API_URL", "https://ohdear.app/api"),
			EndpointURL: env.String("OH_DEAR_PING_ENDPOINT_URL", ""), Queue: env.String("OH_DEAR_QUEUE", ""),
			SendStartingPing: env.Bool("OH_DEAR_SEND_STARTING_PING", false),
			RetryDelay:       time.Duration(env.Int("OH_DEAR_RETRY_DELAY_MS", 10000)) * time.Millisecond,
			Attempts:         3, Lifetime: 10 * time.Minute, Debug: env.Bool("OH_DEAR_DEBUG_LOGGING", false),
		},
	}
	for _, change := range p.configure {
		change(&cfg)
	}
	cfg.Tasks = maps.Clone(cfg.Tasks)
	if cfg.Store == nil || cfg.PingJob == nil || cfg.RetentionDays < 0 || cfg.Grace < 0 || cfg.OhDear.Attempts < 1 || cfg.OhDear.RetryDelay < 0 || cfg.OhDear.Lifetime <= 0 {
		return fmt.Errorf("schedule-monitor: invalid store, job, retention, grace or retry settings")
	}
	for name, options := range cfg.Tasks {
		if options.Grace != nil {
			if *options.Grace < 0 {
				return fmt.Errorf("schedule-monitor: negative grace for %q", name)
			}
			grace := *options.Grace
			options.Grace = &grace
			cfg.Tasks[name] = options
		}
	}
	m := &Monitor{cfg: cfg}
	app.Services(m)
	app.Schedule(func(_ context.Context, s *schedule.Schedule) { m.schedule = s })
	app.Jobs(cfg.PingJob(0))
	app.Listeners(
		laravel.Listen(func(ctx context.Context, e schedule.TaskStarting) error {
			return m.record(ctx, e.Task, Starting, schedule.Result{})
		}),
		laravel.Listen(func(ctx context.Context, e schedule.TaskSkipped) error {
			return m.record(ctx, e.Task, Skipped, schedule.Result{})
		}),
		laravel.Listen(func(ctx context.Context, e schedule.TaskFinished) error {
			// Failed tasks emit TaskFailed next, including failures before a start.
			if e.Result.Err != nil {
				return nil
			}
			return m.record(ctx, e.Result.Task, Finished, e.Result)
		}),
		laravel.Listen(func(ctx context.Context, e schedule.TaskFailed) error {
			return m.record(ctx, e.Result.Task, Failed, e.Result)
		}),
	)
	app.Commands(&syncCommand{}, &listCommand{}, &verifyCommand{}, &pruneCommand{})
	if cfg.Migrations {
		app.Migrations(migrations.All...)
	}
	return nil
}

// From returns the monitor installed in ctx's application.
func From(ctx context.Context) *Monitor { return laravel.ServicesOf[*Monitor](ctx) }

// Definition is the persisted monitoring policy for a native task.
type Definition struct {
	Name           string `json:"name"`
	Type           string `json:"type"`
	CronExpression string `json:"cron_expression"`
	Timezone       string `json:"timezone"`
	GraceSeconds   int64  `json:"grace_seconds"`
}

// Definitions returns named, environment-matching tasks, keeping the first duplicate like PHP.
func (m *Monitor) Definitions(ctx context.Context) ([]Definition, error) {
	var definitions []Definition
	seen := map[string]bool{}
	for _, task := range m.schedule.Tasks() {
		if !m.monitors(ctx, task) || seen[task.Name] {
			continue
		}
		if task.Repeat != 0 {
			return nil, fmt.Errorf("schedule-monitor: sub-minute task %q is unsupported", task.Name)
		}
		seen[task.Name] = true
		grace := m.cfg.Grace
		if option := m.cfg.Tasks[task.Name]; option.Grace != nil {
			grace = *option.Grace
		}
		kind := "callback"
		if task.Command != "" {
			kind = "command"
		}
		definitions = append(definitions, Definition{task.Name, kind, task.Expression, "UTC", int64(grace / time.Second)})
	}
	return definitions, nil
}

func (m *Monitor) monitors(ctx context.Context, task schedule.TaskInfo) bool {
	return strings.TrimSpace(task.Name) != "" && !m.cfg.Tasks[task.Name].Ignore &&
		(len(task.Environments) == 0 || slices.Contains(task.Environments, string(config.From(ctx).App.Env)))
}

// Sync preserves history, updates definitions and removes old tasks unless keepOld is true.
// With an Oh Dear monitor ID configured it also changes that remote monitor's cron checks.
func (m *Monitor) Sync(ctx context.Context, keepOld bool) error {
	definitions, err := m.Definitions(ctx)
	if err != nil {
		return err
	}
	localOnly := make([]string, 0)
	for _, task := range definitions {
		if m.cfg.Tasks[task.Name].LocalOnly {
			localOnly = append(localOnly, task.Name)
		}
	}
	if err := m.cfg.Store.Sync(ctx, definitions, localOnly, keepOld, date.Now(ctx)); err != nil {
		return err
	}
	if m.cfg.OhDear.MonitorID == 0 {
		return nil
	}
	return m.syncOhDear(ctx, keepOld)
}

func (m *Monitor) record(ctx context.Context, task schedule.TaskInfo, kind string, result schedule.Result) error {
	if !m.monitors(ctx, task) {
		return nil
	}
	meta := map[string]any{}
	var outputErr error
	var mem runtime.MemStats
	if kind != Skipped {
		runtime.ReadMemStats(&mem)
		meta["memory"] = mem.Alloc
	}
	if kind == Finished || kind == Failed {
		meta["runtime"], meta["exit_code"] = result.Duration.Seconds(), result.ExitCode
		if result.Err != nil {
			meta["failure_message"] = string([]rune(result.Err.Error())[:min(len([]rune(result.Err.Error())), 255)])
		}
		if m.cfg.Tasks[task.Name].StoreOutput && result.Output != "" {
			output, err := os.ReadFile(result.Output)
			if err != nil {
				outputErr = fmt.Errorf("schedule-monitor: read task output: %w", err)
			}
			if len(output) > 0 {
				meta["output"] = string(output)
			}
		}
	}
	pending := !m.cfg.Tasks[task.Name].LocalOnly && (kind == Finished || kind == Failed || (kind == Starting && m.cfg.OhDear.SendStartingPing))
	log, err := m.cfg.Store.Record(ctx, task.Name, kind, meta, pending, date.Now(ctx))
	if err != nil || log == nil || !log.Pending {
		return errors.Join(err, outputErr)
	}
	_, err = queue.OnQueue(m.cfg.OhDear.Queue).Dispatch(ctx, m.cfg.PingJob(log.ID))
	return errors.Join(err, outputErr)
}

// Status includes persisted history and the next expected completion deadline.
type Status struct {
	Task     Task      `json:"task"`
	Health   string    `json:"health"`
	NextDue  time.Time `json:"next_due"`
	Deadline time.Time `json:"deadline"`
}

// Statuses never advances a missed deadline without a successful completion.
func (m *Monitor) Statuses(ctx context.Context) ([]Status, error) {
	tasks, err := m.cfg.Store.Tasks(ctx)
	if err != nil {
		return nil, err
	}
	statuses := make([]Status, 0, len(tasks))
	for _, task := range tasks {
		baseline := task.CreatedAt.Truncate(time.Minute).Add(-time.Nanosecond)
		if task.LastFinishedAt != nil {
			baseline = *task.LastFinishedAt
		}
		native := schedule.New(schedule.Config{})
		native.Call(task.Name, func(context.Context) error { return nil }).Cron(task.CronExpression)
		if err := native.Check(); err != nil {
			return nil, err
		}
		listed, err := native.List(ctx, baseline.UTC())
		if err != nil {
			return nil, err
		}
		next := listed[0].Next
		deadline := next.Add(time.Duration(task.GraceSeconds) * time.Second)
		health := "healthy"
		if task.LastStartedAt != nil && (task.LastFinishedAt == nil || task.LastStartedAt.After(*task.LastFinishedAt)) {
			health = "running"
		}
		if next.IsZero() || date.Now(ctx).After(deadline) {
			health = "late"
		}
		if task.LastTerminal == Failed {
			health = "failed"
		}
		statuses = append(statuses, Status{task, health, next, deadline})
	}
	return statuses, nil
}

// Logs reads task history newest first from the configured task and log store.
func (m *Monitor) Logs(ctx context.Context, name string) ([]LogItem, error) {
	return m.cfg.Store.Logs(ctx, name)
}

// Prune deletes log items at or before the configured retention cutoff, except pending pings.
func (m *Monitor) Prune(ctx context.Context) (int64, error) {
	return m.cfg.Store.Prune(ctx, date.Now(ctx).AddDate(0, 0, -m.cfg.RetentionDays))
}

var _ laravel.Package = (*Package)(nil)
