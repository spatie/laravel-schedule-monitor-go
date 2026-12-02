package schedulemonitor_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	sm "github.com/spatie/laravel-schedule-monitor-go"
	laravel "go.laravel.com"
	"go.laravel.com/db"
	"go.laravel.com/event"
	"go.laravel.com/laraveltest"
	"go.laravel.com/model"
	"go.laravel.com/queuetest"
	"go.laravel.com/schedule"
	"go.laravel.com/schema"
)

func TestRemoteSyncKeepOldAndSerializedWorker(t *testing.T) {
	var mu sync.Mutex
	var pings, creates, syncs int
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/monitors/42":
			if r.Header.Get("Authorization") != "Bearer test-token" || r.Method != "GET" {
				t.Error("verification auth or method")
			}
			fmt.Fprint(w, `{"id":42}`)
		case "/api/monitors/42/cron-checks/sync":
			syncs++
			var body struct {
				Checks []sm.CronCheck `json:"cron_checks"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if len(body.Checks) != 1 || body.Checks[0].Name != "cleanup" || body.Checks[0].GraceTimeInMinutes != 5 || body.Checks[0].ServerTimezone != "UTC" {
				t.Errorf("payload = %+v", body)
			}
			fmt.Fprintf(w, `[{"name":"cleanup","uuid":"abc-123","ping_url":%q}]`, server.URL+"/ping/abc-123")
		case "/api/monitors/42/cron-checks":
			creates++
			fmt.Fprintf(w, `{"name":"cleanup","uuid":"abc-123","ping_url":%q}`, server.URL+"/ping/abc-123")
		case "/ping/abc-123/finished":
			pings++
			if r.Header.Get("Authorization") != "" {
				t.Error("API token leaked to ping endpoint")
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["runtime"] != 2.75 || body["exit_code"] != float64(0) || body["output"] != nil {
				t.Errorf("ping payload = %+v", body)
			}
			fmt.Fprint(w, `{}`)
		default:
			t.Errorf("unexpected request: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	c := newApp(t, sm.New(func(cfg *sm.Config) {
		cfg.OhDear.Token = "test-token"
		cfg.OhDear.MonitorID = 42
		cfg.OhDear.APIURL = server.URL + "/api"
		cfg.OhDear.Queue = "monitoring"
	}), hourly, laraveltest.Queue("database"))
	c.Command("schedule-monitor:verify").AssertSuccessful()
	c.Command("schedule-monitor:sync --keep-old").AssertSuccessful()
	c.Command("schedule-monitor:sync --keep-old").AssertSuccessful()
	c.Command("schedule-monitor:sync").AssertSuccessful()
	dispatch(t, c, schedule.TaskFinished{Result: schedule.Result{Task: schedule.TaskInfo{Name: "cleanup"}, Duration: 2750 * time.Millisecond}})
	c.AssertDatabaseCount("jobs", 1)
	c.Command("queue:work --queue=monitoring --stop-when-empty").AssertSuccessful()
	c.AssertDatabaseCount("jobs", 0)
	logs, err := sm.From(c.Context()).Logs(c.Context(), "cleanup")
	must(t, err)
	if len(logs) != 1 || logs[0].Pending || status(t, c).Task.LastPingedAt == nil {
		t.Fatalf("delivery state = %+v", logs)
	}
	must(t, sm.From(c.Context()).Ping(c.Context(), logs[0].ID))
	mu.Lock()
	defer mu.Unlock()
	if pings != 1 || creates != 1 || syncs != 1 {
		t.Fatalf("pings=%d creates=%d syncs=%d", pings, creates, syncs)
	}
}

func TestPingRetriesFailureEventExpiryAndPayloads(t *testing.T) {
	for _, starting := range []bool{false, true} {
		t.Run(fmt.Sprint(starting), func(t *testing.T) {
			var calls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(503) }))
			defer server.Close()
			var failures []sm.OhDearPingFailed
			c := newApp(t, sm.New(func(cfg *sm.Config) { cfg.OhDear.SendStartingPing = starting; cfg.OhDear.RetryDelay = 0 }), hourly, laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
				options.Listeners = append(options.Listeners, laravel.Listen(func(_ context.Context, e sm.OhDearPingFailed) error { failures = append(failures, e); return nil }))
			}))
			queued := queuetest.New(c)
			must(t, sm.From(c.Context()).Sync(c.Context(), false))
			must(t, (sm.DatabaseStore{}).BindPing(c.Context(), "cleanup", server.URL+"/secret", epoch))
			dispatch(t, c, schedule.TaskStarting{Task: schedule.TaskInfo{Name: "cleanup"}})
			if !starting {
				queued.AssertNothingPushed()
			}
			dispatch(t, c, schedule.TaskFinished{Result: schedule.Result{Task: schedule.TaskInfo{Name: "cleanup"}}})
			jobs := queued.Pushed[sm.PingOhDearJob]()
			want := 1
			if starting {
				want = 2
			}
			if len(jobs) != want {
				t.Fatalf("jobs=%d", len(jobs))
			}
			err := sm.From(c.Context()).Ping(c.Context(), jobs[len(jobs)-1].Job.LogID)
			if err == nil || strings.Contains(err.Error(), "secret") || calls != 3 || len(failures) != 1 || failures[0].Status != 503 {
				t.Fatalf("failure=%v calls=%d events=%+v", err, calls, failures)
			}
			logs, err := sm.From(c.Context()).Logs(c.Context(), "cleanup")
			must(t, err)
			if !logs[0].Pending {
				t.Fatal("failed ping acknowledged")
			}
			c.Travel(11 * time.Minute)
			must(t, sm.From(c.Context()).Ping(c.Context(), logs[0].ID))
			if status(t, c).Task.LastPingedAt != nil || calls != 3 {
				t.Fatal("expired ping was sent")
			}
		})
	}
}

func TestCustomPingEndpointAndStartingPayloads(t *testing.T) {
	type request struct {
		path string
		data map[string]any
	}
	received := make(chan request, 3)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sync") {
			fmt.Fprint(w, `[{"name":"cleanup","uuid":"selected-check","ping_url":"https://not-used.example/ping"}]`)
			return
		}
		var data map[string]any
		if err := json.NewDecoder(r.Body).Decode(&data); err != nil {
			t.Error(err)
		}
		received <- request{r.URL.Path, data}
		fmt.Fprint(w, `{}`)
	}))
	defer server.Close()
	c := newApp(t, sm.New(func(cfg *sm.Config) {
		cfg.OhDear.Token = "token"
		cfg.OhDear.MonitorID = 7
		cfg.OhDear.APIURL = server.URL
		cfg.OhDear.EndpointURL = server.URL + "/custom/"
		cfg.OhDear.SendStartingPing = true
	}), hourly)
	queued := queuetest.New(c)
	must(t, sm.From(c.Context()).Sync(c.Context(), false))
	dispatch(t, c, schedule.TaskStarting{Task: schedule.TaskInfo{Name: "cleanup"}})
	dispatch(t, c, schedule.TaskFinished{Result: schedule.Result{Task: schedule.TaskInfo{Name: "cleanup"}, Duration: 3 * time.Second}})
	dispatch(t, c, schedule.TaskFailed{Result: schedule.Result{Task: schedule.TaskInfo{Name: "cleanup"}, Err: fmt.Errorf("application failure")}})
	jobs := queued.Pushed[sm.PingOhDearJob]()
	if len(jobs) != 3 {
		t.Fatal(jobs)
	}
	for _, job := range jobs {
		c.Attempt(job.Job).AssertSucceeded()
	}
	start, finish, failure := <-received, <-received, <-received
	if start.path != "/custom/selected-check/starting" || len(start.data) != 0 {
		t.Fatal(start)
	}
	if finish.path != "/custom/selected-check/finished" || finish.data["runtime"] != nil || finish.data["memory"] == nil || finish.data["exit_code"] != float64(0) {
		t.Fatal(finish)
	}
	if failure.path != "/custom/selected-check/failed" || len(failure.data) != 1 || failure.data["failure_message"] != "application failure" {
		t.Fatal(failure)
	}
}

// These application-owned models add a tenant marker without embedding package models.
type customTask struct {
	ID     int64
	Name   string
	Marker string
}

func (customTask) TableName() string { return "monitored_scheduled_tasks" }

type customLog struct {
	ID     int64
	Marker string
}

func (customLog) TableName() string { return "monitored_scheduled_task_log_items" }

type customStore struct{ sm.DatabaseStore }

func (s customStore) Sync(ctx context.Context, defs []sm.Definition, local []string, keep bool, now time.Time) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := s.DatabaseStore.Sync(ctx, defs, local, keep, now); err != nil {
			return err
		}
		for _, def := range defs {
			task, err := model.Query[customTask]().WhereEq("name", def.Name).First(ctx)
			if err != nil {
				return err
			}
			task.Marker = "application-task"
			if err := model.Save(ctx, &task); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s customStore) Record(ctx context.Context, name, kind string, meta map[string]any, pending bool, now time.Time) (item *sm.LogItem, err error) {
	err = db.Transaction(ctx, func(ctx context.Context) error {
		var err error
		item, err = s.DatabaseStore.Record(ctx, name, kind, meta, pending, now)
		if err != nil || item == nil {
			return err
		}
		log, err := model.Find[customLog](ctx, item.ID)
		if err != nil {
			return err
		}
		log.Marker = "application-log"
		return model.Save(ctx, &log)
	})
	return
}

type customPingJob struct {
	ID int64 `json:"id"`
}

func (j customPingJob) Handle(ctx context.Context) error { return sm.From(ctx).Ping(ctx, j.ID) }

func TestCustomModelsAndJobWorkThroughPersistenceAndWorker(t *testing.T) {
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; fmt.Fprint(w, `{}`) }))
	defer server.Close()
	c := newApp(t, sm.New(func(cfg *sm.Config) {
		cfg.Store = customStore{}
		cfg.PingJob = func(id int64) any { return customPingJob{ID: id} }
	}), hourly, laraveltest.Queue("database"), laraveltest.OptionFunc(func(_ testing.TB, options *laravel.Options) {
		options.Migrations = append(options.Migrations, db.Migration{Name: "2026_12_02_230003_custom_models", Run: func(ctx context.Context) error {
			if err := schema.Alter(ctx, "monitored_scheduled_tasks", func(t *schema.Blueprint) { t.String("marker").Default("") }); err != nil {
				return err
			}
			return schema.Alter(ctx, "monitored_scheduled_task_log_items", func(t *schema.Blueprint) { t.String("marker").Default("") })
		}})
	}))
	c.Command("schedule-monitor:sync").AssertSuccessful()
	must(t, (sm.DatabaseStore{}).BindPing(c.Context(), "cleanup", server.URL, epoch))
	dispatch(t, c, schedule.TaskFinished{Result: schedule.Result{Task: schedule.TaskInfo{Name: "cleanup"}}})
	c.AssertDatabaseHas("monitored_scheduled_tasks", db.Values{"name": "cleanup", "marker": "application-task"})
	c.AssertDatabaseHas("monitored_scheduled_task_log_items", db.Values{"marker": "application-log", "pending": true})
	c.Command("queue:work --stop-when-empty").AssertSuccessful()
	if calls != 1 || status(t, c).Task.LastPingedAt == nil {
		t.Fatal("custom worker did not deliver")
	}
	c.AssertDatabaseHas("monitored_scheduled_task_log_items", db.Values{"marker": "application-log", "pending": false})
}

func TestMalformedRemoteResponseDoesNotBindAndLocalOnlyClearsPings(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name":"wrong","ping_url":"https://example.com"}]`)
	}))
	defer server.Close()
	c := newApp(t, sm.New(func(cfg *sm.Config) {
		cfg.OhDear.Token = "token"
		cfg.OhDear.MonitorID = 3
		cfg.OhDear.APIURL = server.URL
	}), hourly)
	if err := sm.From(c.Context()).Sync(c.Context(), false); err == nil {
		t.Fatal("accepted wrong task binding")
	}
	if status(t, c).Task.PingURL != nil {
		t.Fatal("bound invalid response")
	}
	store := sm.DatabaseStore{}
	must(t, store.BindPing(c.Context(), "cleanup", "https://example.com/ping", epoch))
	log, err := store.Record(c.Context(), "cleanup", sm.Finished, nil, true, epoch)
	must(t, err)
	must(t, store.Sync(c.Context(), []sm.Definition{{Name: "cleanup", CronExpression: "0 * * * *", Timezone: "UTC", Type: "callback"}}, []string{"cleanup"}, true, epoch))
	read, task, err := store.FindLog(c.Context(), log.ID)
	must(t, err)
	if read.Pending || task.PingURL != nil {
		t.Fatal("local-only retained pending delivery")
	}
	if err := event.Dispatch(c.Context(), schedule.TaskSkipped{Task: schedule.TaskInfo{Name: "cleanup"}}); err != nil {
		t.Fatal(err)
	}
}
