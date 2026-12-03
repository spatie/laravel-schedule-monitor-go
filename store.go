package schedulemonitor

import (
	"context"
	"time"

	"go.laravel.com/db"
)

const (
	Starting = "starting"
	Finished = "finished"
	Failed   = "failed"
	Skipped  = "skipped"
)

// Task is the default persisted task model. Custom stores may use their own models and tables.
type Task struct {
	ID                   int64      `json:"id"`
	Name                 string     `json:"name"`
	Type                 string     `json:"type"`
	CronExpression       string     `json:"cron_expression"`
	Timezone             string     `json:"timezone"`
	GraceSeconds         int64      `json:"grace_seconds"`
	PingURL              *string    `json:"-"`
	LastTerminal         string     `json:"last_terminal"`
	LastStartedAt        *time.Time `json:"last_started_at"`
	LastFinishedAt       *time.Time `json:"last_finished_at"`
	LastFailedAt         *time.Time `json:"last_failed_at"`
	LastSkippedAt        *time.Time `json:"last_skipped_at"`
	LastPingedAt         *time.Time `json:"last_pinged_at"`
	RegisteredOnOhDearAt *time.Time `json:"registered_on_oh_dear_at"`
	CreatedAt            time.Time  `json:"created_at"`
	LogItems             []LogItem  `json:"log_items,omitzero" model:"has_many,foreign_key=monitored_scheduled_task_id"`
}

func (Task) TableName() string { return "monitored_scheduled_tasks" }

// LogItem contains event metrics and a durable pending-delivery marker.
type LogItem struct {
	ID                       int64                   `json:"id"`
	MonitoredScheduledTaskID int64                   `json:"monitored_scheduled_task_id"`
	Type                     string                  `json:"type"`
	Meta                     db.JSON[map[string]any] `json:"meta"`
	Pending                  bool                    `json:"pending"`
	CreatedAt                time.Time               `json:"created_at"`
	Task                     *Task                   `json:"task,omitzero" model:"belongs_to,foreign_key=monitored_scheduled_task_id"`
}

func (LogItem) TableName() string { return "monitored_scheduled_task_log_items" }

// Store is the model extension point. All commands, listeners and workers use it.
// Record must atomically persist the log and timestamps, returning nil for unknown tasks.
// Sync must preserve history and the original CreatedAt of retained tasks.
type Store interface {
	Sync(context.Context, []Definition, []string, bool, time.Time) error
	Tasks(context.Context) ([]Task, error)
	Record(context.Context, string, string, map[string]any, bool, time.Time) (*LogItem, error)
	Logs(context.Context, string) ([]LogItem, error)
	FindLog(context.Context, int64) (*LogItem, *Task, error)
	BindPing(context.Context, string, string, time.Time) error
	// A zero task ID acknowledges an expired log without changing LastPingedAt.
	MarkPinged(context.Context, int64, int64, time.Time) error
	Prune(context.Context, time.Time) (int64, error)
}

// DatabaseStore uses the native query builder. Override either table alongside your migrations.
type DatabaseStore struct{ TasksTable, LogsTable string }

func (s DatabaseStore) tasks() *db.Query {
	name := s.TasksTable
	if name == "" {
		name = "monitored_scheduled_tasks"
	}
	return db.Table(name)
}
func (s DatabaseStore) logs() *db.Query {
	name := s.LogsTable
	if name == "" {
		name = "monitored_scheduled_task_log_items"
	}
	return db.Table(name)
}

func (s DatabaseStore) Tasks(ctx context.Context) ([]Task, error) {
	return s.tasks().OrderBy("id").Get[Task](ctx)
}

func (s DatabaseStore) Sync(ctx context.Context, definitions []Definition, localOnly []string, keepOld bool, now time.Time) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		names := make([]string, 0, len(definitions))
		for _, task := range definitions {
			names = append(names, task.Name)
			old, err := s.tasks().WhereEq("name", task.Name).First[Task](ctx)
			if err != nil && !db.IsNotFound(err) {
				return err
			}
			values := db.Values{"type": task.Type, "cron_expression": task.CronExpression, "timezone": task.Timezone, "grace_seconds": task.GraceSeconds}
			if db.IsNotFound(err) {
				values["name"], values["created_at"] = task.Name, now
				if err := s.tasks().Insert(ctx, values); err != nil {
					return err
				}
			} else if _, err := s.tasks().WhereEq("id", old.ID).Update(ctx, values); err != nil {
				return err
			}
		}
		if len(localOnly) > 0 {
			ids := s.tasks().Select("id").WhereIn("name", localOnly)
			if _, err := s.logs().WhereIn("monitored_scheduled_task_id", ids).Update(ctx, db.Values{"pending": false}); err != nil {
				return err
			}
			if _, err := s.tasks().WhereIn("name", localOnly).Update(ctx, db.Values{"ping_url": nil}); err != nil {
				return err
			}
		}
		if !keepOld {
			ids := s.tasks().Select("id").WhereNotIn("name", names)
			if _, err := s.logs().WhereIn("monitored_scheduled_task_id", ids).Delete(ctx); err != nil {
				return err
			}
			_, err := s.tasks().WhereNotIn("name", names).Delete(ctx)
			return err
		}
		return nil
	})
}

func (s DatabaseStore) Record(ctx context.Context, name, kind string, meta map[string]any, pending bool, now time.Time) (log *LogItem, err error) {
	err = db.Transaction(ctx, func(ctx context.Context) error {
		task, err := s.tasks().WhereEq("name", name).First[Task](ctx)
		if db.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		pending = pending && task.PingURL != nil && *task.PingURL != ""
		values := db.Values{}
		switch kind {
		case Starting:
			values["last_started_at"] = now
		case Finished:
			values["last_finished_at"], values["last_terminal"] = now, kind
		case Failed:
			values["last_failed_at"], values["last_terminal"] = now, kind
		case Skipped:
			values["last_skipped_at"] = now
		}
		if _, err := s.tasks().WhereEq("id", task.ID).Update(ctx, values); err != nil {
			return err
		}
		id, err := s.logs().InsertGetID(ctx, db.Values{"monitored_scheduled_task_id": task.ID, "type": kind, "meta": db.NewJSON(meta), "pending": pending, "created_at": now})
		if err != nil {
			return err
		}
		log = &LogItem{ID: id, MonitoredScheduledTaskID: task.ID, Type: kind, Meta: db.NewJSON(meta), Pending: pending, CreatedAt: now}
		return nil
	})
	return
}

func (s DatabaseStore) Logs(ctx context.Context, name string) ([]LogItem, error) {
	return s.logs().WhereIn("monitored_scheduled_task_id", s.tasks().Select("id").WhereEq("name", name)).OrderByDesc("id").Get[LogItem](ctx)
}

func (s DatabaseStore) FindLog(ctx context.Context, id int64) (*LogItem, *Task, error) {
	log, err := s.logs().WhereEq("id", id).First[LogItem](ctx)
	if db.IsNotFound(err) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	task, err := s.tasks().WhereEq("id", log.MonitoredScheduledTaskID).First[Task](ctx)
	if db.IsNotFound(err) {
		return nil, nil, nil
	}
	return &log, &task, err
}

func (s DatabaseStore) BindPing(ctx context.Context, name, url string, now time.Time) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := s.tasks().WhereEq("name", name).WhereNull("registered_on_oh_dear_at").Update(ctx, db.Values{"registered_on_oh_dear_at": now}); err != nil {
			return err
		}
		_, err := s.tasks().WhereEq("name", name).Update(ctx, db.Values{"ping_url": url})
		return err
	})
}

func (s DatabaseStore) MarkPinged(ctx context.Context, logID, taskID int64, now time.Time) error {
	return db.Transaction(ctx, func(ctx context.Context) error {
		if _, err := s.logs().WhereEq("id", logID).Update(ctx, db.Values{"pending": false}); err != nil {
			return err
		}
		if taskID == 0 {
			return nil
		}
		_, err := s.tasks().WhereEq("id", taskID).Update(ctx, db.Values{"last_pinged_at": now})
		return err
	})
}

func (s DatabaseStore) Prune(ctx context.Context, cutoff time.Time) (int64, error) {
	return s.logs().WhereLe("created_at", cutoff).WhereEq("pending", false).Delete(ctx)
}
