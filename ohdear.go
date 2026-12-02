package schedulemonitor

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"go.laravel.com/date"
	"go.laravel.com/event"
	"go.laravel.com/httpclient"
	"go.laravel.com/queue"
)

// OhDearConfig controls API registration and queued ping delivery.
type OhDearConfig struct {
	Token            string
	MonitorID        int
	APIURL           string
	EndpointURL      string
	Queue            string
	SendStartingPing bool
	Attempts         int
	RetryDelay       time.Duration
	Lifetime         time.Duration
	Debug            bool
}

// CronCheck is the remote API's registration and ping binding.
type CronCheck struct {
	Name               string `json:"name"`
	Type               string `json:"type"`
	CronExpression     string `json:"cron_expression"`
	GraceTimeInMinutes int64  `json:"grace_time_in_minutes"`
	ServerTimezone     string `json:"server_timezone"`
	Description        string `json:"description"`
	UUID               string `json:"uuid,omitempty"`
	PingURL            string `json:"ping_url,omitempty"`
}

// OhDearPingFailed is dispatched after a failed HTTP delivery pass.
// Error intentionally omits the secret ping URL and response body.
type OhDearPingFailed struct {
	LogItem  LogItem
	Status   int
	Duration time.Duration
	Error    error
}

// PingOhDearJob carries only a persisted log ID. A real worker resolves the configured Store.
type PingOhDearJob struct {
	LogID int64 `json:"log_id"`
}

func (j PingOhDearJob) Handle(ctx context.Context) error { return From(ctx).Ping(ctx, j.LogID) }
func (PingOhDearJob) JobOptions() queue.Options {
	return queue.Options{RetryFor: 10 * time.Minute, Backoff: []time.Duration{10 * time.Second}}
}

func validURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http") && u.User == nil && u.Fragment == "" && u.RawQuery == ""
}

func noRedirect(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }

func (m *Monitor) api() (*httpclient.Client, error) {
	if m.cfg.OhDear.Token == "" || m.cfg.OhDear.MonitorID <= 0 {
		return nil, errors.New("schedule-monitor: Oh Dear API token and monitor ID are required")
	}
	if !validURL(m.cfg.OhDear.APIURL) {
		return nil, errors.New("schedule-monitor: invalid Oh Dear API URL")
	}
	if m.cfg.OhDear.EndpointURL != "" && !validURL(m.cfg.OhDear.EndpointURL) {
		return nil, errors.New("schedule-monitor: invalid Oh Dear ping endpoint")
	}
	return httpclient.Token(m.cfg.OhDear.Token).Timeout(10 * time.Second).Retry(1).CheckRedirect(noRedirect), nil
}

// Verify checks the configured API token and monitor with a read-only request.
func (m *Monitor) Verify(ctx context.Context) error {
	client, err := m.api()
	if err != nil {
		return err
	}
	_, err = client.Get(ctx, fmt.Sprintf("%s/monitors/%d", strings.TrimRight(m.cfg.OhDear.APIURL, "/"), m.cfg.OhDear.MonitorID))
	if err != nil {
		return errors.New("schedule-monitor: could not verify Oh Dear connection")
	}
	return nil
}

func (m *Monitor) syncOhDear(ctx context.Context, keepOld bool) error {
	client, err := m.api()
	if err != nil {
		return err
	}
	definitions, err := m.Definitions(ctx)
	if err != nil {
		return err
	}
	tasks, err := m.cfg.Store.Tasks(ctx)
	if err != nil {
		return err
	}
	registered := map[string]bool{}
	for _, task := range tasks {
		registered[task.Name] = task.RegisteredOnOhDearAt != nil
	}
	checks := []CronCheck{}
	expected := map[string]bool{}
	for _, task := range definitions {
		if m.cfg.Tasks[task.Name].LocalOnly || (keepOld && registered[task.Name]) {
			continue
		}
		checks = append(checks, CronCheck{Name: task.Name, Type: "cron", CronExpression: task.CronExpression, GraceTimeInMinutes: (task.GraceSeconds + 59) / 60, ServerTimezone: task.Timezone})
		expected[task.Name] = true
	}
	endpoint := fmt.Sprintf("%s/monitors/%d/cron-checks", strings.TrimRight(m.cfg.OhDear.APIURL, "/"), m.cfg.OhDear.MonitorID)
	bind := func(checks []CronCheck, expected map[string]bool) error {
		bindings := map[string]string{}
		for _, check := range checks {
			if !expected[check.Name] || bindings[check.Name] != "" {
				return errors.New("schedule-monitor: unexpected or duplicate Oh Dear check")
			}
			ping := check.PingURL
			if m.cfg.OhDear.EndpointURL != "" {
				if check.UUID == "" || strings.ContainsAny(check.UUID, "/?#\\%") || check.UUID == "." || check.UUID == ".." {
					return errors.New("schedule-monitor: invalid Oh Dear UUID")
				}
				ping = strings.TrimRight(m.cfg.OhDear.EndpointURL, "/") + "/" + check.UUID
			}
			if !validURL(ping) {
				return errors.New("schedule-monitor: invalid Oh Dear ping URL")
			}
			bindings[check.Name] = ping
		}
		if len(bindings) != len(expected) {
			return errors.New("schedule-monitor: missing Oh Dear checks")
		}
		for name, ping := range bindings {
			if err := m.cfg.Store.BindPing(ctx, name, ping, date.Now(ctx)); err != nil {
				return err
			}
		}
		return nil
	}
	if keepOld {
		for _, check := range checks {
			created, err := client.JSON(check).PostJSON[CronCheck](ctx, endpoint)
			if err != nil {
				return errors.New("schedule-monitor: could not create Oh Dear cron check")
			}
			if err := bind([]CronCheck{created}, map[string]bool{check.Name: true}); err != nil {
				return err
			}
		}
		return nil
	}
	response, err := client.JSON(map[string]any{"cron_checks": checks}).PostJSON[[]CronCheck](ctx, endpoint+"/sync")
	if err != nil {
		return errors.New("schedule-monitor: could not sync Oh Dear cron checks")
	}
	return bind(response, expected)
}

// Ping delivers an unacknowledged log. Missing, expired and already delivered logs are skipped.
// Delivery is at least once. A crash between HTTP success and acknowledgement may resend.
func (m *Monitor) Ping(ctx context.Context, logID int64) error {
	log, task, err := m.cfg.Store.FindLog(ctx, logID)
	if err != nil || log == nil || task == nil || !log.Pending {
		return err
	}
	if date.Now(ctx).Sub(log.CreatedAt) > m.cfg.OhDear.Lifetime {
		return m.cfg.Store.MarkPinged(ctx, log.ID, 0, time.Time{})
	}
	if task.PingURL == nil || !validURL(*task.PingURL) {
		return errors.New("schedule-monitor: invalid Oh Dear ping URL")
	}
	data := map[string]any{}
	keys := []string{}
	switch log.Type {
	case Starting:
	case Finished:
		keys = []string{"exit_code", "memory"}
		if !m.cfg.OhDear.SendStartingPing {
			keys = append(keys, "runtime")
		}
	case Failed:
		keys = []string{"failure_message"}
	default:
		return errors.New("schedule-monitor: invalid ping event type")
	}
	for _, key := range keys {
		if value, ok := log.Meta.V[key]; ok {
			data[key] = value
		}
	}
	started := time.Now()
	response, err := httpclient.Timeout(10*time.Second).Retry(m.cfg.OhDear.Attempts, m.cfg.OhDear.RetryDelay).
		CheckRedirect(noRedirect).JSON(data).Post(ctx, strings.TrimRight(*task.PingURL, "/")+"/"+log.Type)
	if err != nil {
		status := 0
		if response != nil {
			status = response.Status
		}
		var failed *httpclient.StatusError
		if errors.As(err, &failed) {
			status = failed.Response.Status
		}
		failure := OhDearPingFailed{*log, status, time.Since(started), errors.New("schedule-monitor: Oh Dear ping failed")}
		if m.cfg.OhDear.Debug {
			slog.WarnContext(ctx, "Oh Dear ping failed", "log_id", log.ID, "status", status, "duration", failure.Duration)
		}
		return errors.Join(failure.Error, ctx.Err(), event.Dispatch(ctx, failure))
	}
	return m.cfg.Store.MarkPinged(ctx, log.ID, task.ID, date.Now(ctx))
}
