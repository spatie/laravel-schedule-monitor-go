---
title: Customization
weight: 5
---

## Models

The package uses `Task` and `LogItem` models. You can query them with Laravel's model API and load their relationships.

```go
func tasksWithLogs(ctx context.Context) ([]schedulemonitor.Task, error) {
	tasks, err := model.Query[schedulemonitor.Task]().OrderBy("id").Get(ctx)
	if err != nil {
		return nil, err
	}
	if err := model.Load(ctx, &tasks, "log_items"); err != nil {
		return nil, err
	}
	return tasks, nil
}
```

Import `go.laravel.com/model`. Use `model.Load(ctx, &log, "task")` to load a log item's task.

To use your own models or tables, implement `schedulemonitor.Store` and set it in the configuration callback. Set `Migrations` to false and register your own migrations when changing the schema. The built-in model relationships use the default tables, so declare relationships on your own models for custom tables.

```go
func configureStore(cfg *schedulemonitor.Config, store schedulemonitor.Store) {
	cfg.Store = store
	cfg.Migrations = false
}
```

## Customizing the Oh Dear ping job

By default, the package dispatches `PingOhDearJob`. To use your own job, set `PingJob` in the configuration callback.

```go
type CustomPingJob struct {
	LogID int64 `json:"log_id"`
}

func (j CustomPingJob) Handle(ctx context.Context) error {
	return schedulemonitor.From(ctx).Ping(ctx, j.LogID)
}

func configurePingJob(cfg *schedulemonitor.Config) {
	cfg.PingJob = func(id int64) any {
		return CustomPingJob{LogID: id}
	}
}
```

The package registers the job type for workers automatically. Always return the same concrete job type from the factory. Keep its fields serializable so a worker can restore it.

Add a `JobOptions() queue.Options` method to customize retries, timeout or queue. Import `go.laravel.com/queue`. A nonempty `OH_DEAR_QUEUE` setting overrides the job's queue.
