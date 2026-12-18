package schedulemonitor_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sm "github.com/spatie/laravel-schedule-monitor-go"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/event"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queue"
	"go.laravel.com/queuetest"
	"go.laravel.com/routing"
	"go.laravel.com/schedule"
	"go.laravel.com/web"
)

var epoch = time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)

func newApp(t testing.TB, pkg laravel.Package, define func(context.Context, *schedule.Schedule), with ...laraveltest.Option) *laraveltest.Client {
	t.Helper()
	with = append([]laraveltest.Option{laraveltest.Env(map[string]string{"DATABASE_URL": "sqlite::memory:"}), laraveltest.RefreshDatabase}, with...)
	c := laraveltest.New(t, laravel.Options{
		Drivers: []db.Driver{sqlite.Driver}, Packages: []laravel.Package{pkg}, Schedule: define,
		Migrations: []db.Migration{{Name: "2026_12_02_230002_create_jobs", Run: queue.CreateTables}},
		Routes: laravel.Routes{Bare: func(r *routing.Router, _ *config.Config) {
			r.Get("/monitor", func(r *web.Request) *web.Response {
				statuses, err := sm.From(r).Statuses(r)
				if err != nil {
					return web.Fail(err)
				}
				return web.JSON(statuses)
			})
		}},
	}, with...)
	c.TravelTo(epoch)
	return c
}

func hourly(_ context.Context, s *schedule.Schedule) {
	s.Call("cleanup", func(context.Context) error { return nil }).Hourly()
}
func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func dispatch(t testing.TB, c *laraveltest.Client, e any) {
	t.Helper()
	must(t, event.Dispatch(c.Context(), e))
}
func status(t testing.TB, c *laraveltest.Client) sm.Status {
	t.Helper()
	statuses, err := sm.From(c.Context()).Statuses(c.Context())
	must(t, err)
	if len(statuses) != 1 {
		t.Fatalf("statuses = %+v", statuses)
	}
	return statuses[0]
}

func TestLifecycleHistoryAndHealth(t *testing.T) {
	c := newApp(t, sm.New(), hourly)
	c.Command("schedule-monitor:list").AssertSuccessful().AssertErrorOutputContains("Ready for monitoring")
	c.Command("schedule-monitor:sync").AssertSuccessful()
	info := schedule.TaskInfo{Name: "cleanup", Expression: "0 * * * *"}
	dispatch(t, c, schedule.TaskStarting{Task: info})
	c.Travel(time.Second)
	failed := schedule.Result{Task: info, Err: errors.New("disk full"), ExitCode: 9, Duration: 2 * time.Second}
	dispatch(t, c, schedule.TaskFinished{Result: failed})
	dispatch(t, c, schedule.TaskFailed{Result: failed})
	logs, err := sm.From(c.Context()).Logs(c.Context(), "cleanup")
	must(t, err)
	if len(logs) != 2 || logs[0].Type != sm.Failed || logs[0].Meta.V["failure_message"] != "disk full" || logs[0].Meta.V["exit_code"] != float64(9) {
		t.Fatalf("history = %+v", logs)
	}
	if got := status(t, c).Health; got != "failed" {
		t.Fatal(got)
	}
	c.Travel(time.Second)
	dispatch(t, c, schedule.TaskStarting{Task: info})
	dispatch(t, c, schedule.TaskSkipped{Task: info})
	if got := status(t, c).Health; got != "failed" {
		t.Fatal("a start or skip cleared failure", got)
	}
	dispatch(t, c, schedule.TaskFinished{Result: schedule.Result{Task: info}})
	if got := status(t, c); got.Health != "healthy" || !got.NextDue.Equal(epoch.Add(time.Hour)) {
		t.Fatalf("recovery = %+v", got)
	}
	c.Get("/monitor").AssertOK().AssertSee("healthy").AssertSee("cleanup")
	c.Command("schedule-monitor:list").AssertSuccessful().AssertOutputContains("cleanup").AssertOutputContains("healthy")
}

func TestMissedCompletionBoundaryAndResync(t *testing.T) {
	c := newApp(t, sm.New(), hourly)
	must(t, sm.From(c.Context()).Sync(c.Context(), false))
	c.Travel(5 * time.Minute)
	if got := status(t, c); got.Health != "healthy" || !got.Deadline.Equal(epoch.Add(5*time.Minute)) {
		t.Fatalf("boundary = %+v", got)
	}
	c.Travel(time.Nanosecond)
	if got := status(t, c).Health; got != "late" {
		t.Fatal(got)
	}
	c.Travel(3 * time.Hour)
	must(t, sm.From(c.Context()).Sync(c.Context(), false))
	if got := status(t, c); got.Health != "late" || !got.NextDue.Equal(epoch) {
		t.Fatalf("resync reset missed deadline: %+v", got)
	}
}

func TestTaskAndLogModelsLoadTheirRelationships(t *testing.T) {
	c := newApp(t, sm.New(), hourly)
	must(t, sm.From(c.Context()).Sync(c.Context(), false))
	store := sm.DatabaseStore{}
	_, err := store.Record(c.Context(), "cleanup", sm.Finished, map[string]any{"exit_code": 0}, false, epoch)
	must(t, err)
	must(t, store.Sync(c.Context(), []sm.Definition{{Name: "other", CronExpression: "* * * * *", Timezone: "UTC"}}, nil, true, epoch))
	_, err = store.Record(c.Context(), "other", sm.Failed, nil, false, epoch)
	must(t, err)
	task, err := model.Query[sm.Task]().WhereEq("name", "cleanup").First(c.Context())
	must(t, err)
	must(t, model.Load(c.Context(), &task, "log_items"))
	if len(task.LogItems) != 1 || task.LogItems[0].Type != sm.Finished {
		t.Fatalf("task history = %+v", task.LogItems)
	}
	log := task.LogItems[0]
	must(t, model.Load(c.Context(), &log, "task"))
	if log.Task == nil || log.Task.ID != task.ID || log.Task.Name != "cleanup" {
		t.Fatalf("log task = %+v", log.Task)
	}
}

func TestLogItemsForeignKeyNameFitsMySQL(t *testing.T) {
	c := newApp(t, sm.New(), hourly)
	// SQLite reports no foreign key names, but its table definition keeps them.
	table, err := db.SelectOne[string](c.Context(), "select sql from sqlite_master where type = 'table' and name = 'monitored_scheduled_task_log_items'")
	must(t, err)
	if !strings.Contains(table, `"monitored_scheduled_task_log_items_task_id_foreign"`) {
		t.Fatalf("log items table = %s", table)
	}
}

func TestSyncFiltersDuplicatesOldTasksAndPreservesHistory(t *testing.T) {
	zero := time.Duration(0)
	c := newApp(t, sm.New(func(cfg *sm.Config) {
		cfg.Tasks["ignored"] = sm.TaskOptions{Ignore: true}
		cfg.Tasks["first"] = sm.TaskOptions{Grace: &zero}
	}), func(_ context.Context, s *schedule.Schedule) {
		s.Call("first", func(context.Context) error { return nil }).Hourly()
		s.Call("first", func(context.Context) error { return nil }).Daily()
		s.Call("ignored", func(context.Context) error { return nil })
		s.Call("production", func(context.Context) error { return nil }).Environments("production")
	})
	store := sm.DatabaseStore{}
	must(t, store.Sync(c.Context(), []sm.Definition{{Name: "obsolete", Type: "callback", CronExpression: "* * * * *", Timezone: "UTC"}}, nil, false, epoch))
	_, err := store.Record(c.Context(), "obsolete", sm.Starting, nil, false, epoch)
	must(t, err)
	must(t, sm.From(c.Context()).Sync(c.Context(), true))
	c.AssertDatabaseCount("monitored_scheduled_tasks", 2)
	c.Command("schedule-monitor:list").AssertSuccessful().AssertErrorOutputContains("Duplicate task name")
	must(t, sm.From(c.Context()).Sync(c.Context(), false))
	c.AssertDatabaseCount("monitored_scheduled_tasks", 1)
	c.AssertDatabaseCount("monitored_scheduled_task_log_items", 0)
	if got := status(t, c); got.Task.Name != "first" || got.Task.GraceSeconds != 0 || got.Task.CronExpression != "0 * * * *" {
		t.Fatalf("first definition = %+v", got)
	}
	dispatch(t, c, schedule.TaskStarting{Task: schedule.TaskInfo{Name: "ignored"}})
	dispatch(t, c, schedule.TaskStarting{Task: schedule.TaskInfo{Name: "unsynced"}})
	c.AssertDatabaseCount("monitored_scheduled_task_log_items", 0)
}

func TestOutputPruningAndCancellation(t *testing.T) {
	c := newApp(t, sm.New(func(cfg *sm.Config) { cfg.Tasks["cleanup"] = sm.TaskOptions{StoreOutput: true} }), hourly)
	must(t, sm.From(c.Context()).Sync(c.Context(), false))
	output := filepath.Join(t.TempDir(), "output.log")
	must(t, os.WriteFile(output, []byte("report complete"), 0600))
	dispatch(t, c, schedule.TaskFinished{Result: schedule.Result{Task: schedule.TaskInfo{Name: "cleanup"}, Output: output, Duration: 1250 * time.Millisecond}})
	logs, err := sm.From(c.Context()).Logs(c.Context(), "cleanup")
	must(t, err)
	if logs[0].Meta.V["output"] != "report complete" || logs[0].Meta.V["runtime"] != 1.25 {
		t.Fatal(logs)
	}
	c.Travel(30*24*time.Hour - time.Second)
	n, err := sm.From(c.Context()).Prune(c.Context())
	must(t, err)
	if n != 0 {
		t.Fatal(n)
	}
	c.Travel(time.Second)
	c.Command("schedule-monitor:prune").AssertSuccessful().AssertErrorOutputContains("Deleted 1 log items")
	if got := status(t, c).Task.LastFinishedAt; got == nil {
		t.Fatal("prune removed health history")
	}
	ctx, cancel := context.WithCancel(c.Context())
	cancel()
	_, err = sm.From(ctx).Statuses(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation = %v", err)
	}
	err = event.Dispatch(c.Context(), schedule.TaskFinished{Result: schedule.Result{Task: schedule.TaskInfo{Name: "cleanup"}, Output: filepath.Join(t.TempDir(), "missing")}})
	if err == nil {
		t.Fatal("output read error was hidden")
	}
	logs, err = sm.From(c.Context()).Logs(c.Context(), "cleanup")
	must(t, err)
	if len(logs) != 1 || logs[0].Type != sm.Finished {
		t.Fatal("output read error lost terminal history", logs)
	}
}

func TestPackageReusedAndCodeOverridesEnvironment(t *testing.T) {
	pkg := sm.New(func(cfg *sm.Config) { cfg.OhDear.SendStartingPing = false })
	first := newApp(t, pkg, hourly, laraveltest.Env(map[string]string{"OH_DEAR_SEND_STARTING_PING": "true"}))
	second := newApp(t, pkg, func(_ context.Context, s *schedule.Schedule) {
		s.Call("another", func(context.Context) error { return nil }).Daily()
	})
	must(t, sm.From(first.Context()).Sync(first.Context(), false))
	must(t, sm.From(second.Context()).Sync(second.Context(), false))
	first.Get("/monitor").AssertOK().AssertSee("cleanup").AssertDontSee("another")
	second.Get("/monitor").AssertOK().AssertSee("another").AssertDontSee("cleanup")
	queued := queuetest.New(first)
	must(t, (sm.DatabaseStore{}).BindPing(first.Context(), "cleanup", "https://example.com/private-ping", epoch))
	dispatch(t, first, schedule.TaskStarting{Task: schedule.TaskInfo{Name: "cleanup"}})
	queued.AssertNothingPushed()
	first.Get("/monitor").AssertOK().AssertDontSee("private-ping")
}

func TestInvalidTypedEnvironmentStopsStartup(t *testing.T) {
	_, err := laravel.New(laravel.Options{Config: laraveltest.Config(), Env: config.NewEnv(map[string]string{"OH_DEAR_SEND_STARTING_PING": "perhaps"}), Packages: []laravel.Package{sm.New()}})
	if err == nil {
		t.Fatal("invalid typed environment was accepted")
	}
}

func TestSubMinuteSchedulesAreRejected(t *testing.T) {
	c := newApp(t, sm.New(), func(_ context.Context, s *schedule.Schedule) {
		s.Call("fast", func(context.Context) error { return nil }).EverySecond()
	})
	if err := sm.From(c.Context()).Sync(c.Context(), false); err == nil {
		t.Fatal("expected explicit sub-minute error")
	}
}

func ExampleNew() {
	grace := 10 * time.Minute
	pkg := sm.New(func(cfg *sm.Config) { cfg.Tasks["reports"] = sm.TaskOptions{Grace: &grace, LocalOnly: true} })
	app, err := laravel.New(laravel.Options{
		Config: laraveltest.Config(), Env: config.NewEnv(nil), Packages: []laravel.Package{pkg},
		Schedule: func(_ context.Context, s *schedule.Schedule) {
			s.Call("reports", func(context.Context) error { return nil }).Daily()
		},
	})
	if err != nil {
		panic(err)
	}
	defer app.Close()
	ctx := app.Context(context.Background())
	definitions, err := sm.From(ctx).Definitions(ctx)
	if err != nil {
		panic(err)
	}
	fmt.Println(definitions[0].Name, definitions[0].GraceSeconds)
	// Output: reports 600
}
