---
title: Customization
weight: 5
---

## Models

The default `Task` and `LogItem` are plain Laravel models with declared relationships. Use Laravel's model API to load them:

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

Import `go.laravel.com/model`. Load the inverse relationship with `model.Load(ctx, &log, "task")`. These model relationships use the default table names. For custom tables, keep using your configured store or declare relationships on your own models.

PHP lets you replace the monitored task and log models. In Go, `Config.Store` owns those operations. Every command, scheduler listener, status query and queued job uses that store, including ping lookup and acknowledgement.

Implement `Store` with your own models, table names, connections and hooks. `DatabaseStore` is exported so you can retain operations that do not need changing. Set `cfg.Migrations = false` when using your own schema and register migrations through the native registrar.

```go
schedulemonitor.New(func(cfg *schedulemonitor.Config) {
    cfg.Store = applicationStore
    cfg.Migrations = false
})
```

`applicationStore` is your implementation of `schedulemonitor.Store`. It must preserve these contracts:

- `Sync` retains task IDs, creation times and health history for existing names. Delete old logs with their tasks when `keepOld` is false. Clear ping URLs and pending markers for local-only names.
- `Record` saves log metadata and task timestamps atomically, and returns nil for unknown names. Return a persisted log with `Pending` set only when it should be queued and a ping URL exists.
- Start and skip events must not clear the last terminal failure. A success sets `LastTerminal` to `finished`. A failure sets it to `failed`, including timestamp ties.
- `FindLog`, `Logs`, `Tasks`, `BindPing` and `MarkPinged` must read and update the same models used by `Record` and `Sync`.
- A zero task ID passed to `MarkPinged` clears only the log's pending marker. This expires a log without claiming the task was pinged.
- `Prune` deletes non-pending logs at or before its cutoff and leaves task health untouched.

The test `TestCustomModelsAndJobWorkThroughPersistenceAndWorker` uses application-owned task and log model types to write extra columns. It verifies the replacement via sync, event persistence, a serialized database-queue job and acknowledgement. Use it as an executable example.

## Jobs

```go
type CustomPingJob struct {
    LogID int64 `json:"log_id"`
}

func (j CustomPingJob) Handle(ctx context.Context) error {
    return schedulemonitor.From(ctx).Ping(ctx, j.LogID)
}

schedulemonitor.New(func(cfg *schedulemonitor.Config) {
    cfg.PingJob = func(id int64) any {
        return CustomPingJob{LogID: id}
    }
})
```

The factory is called with `0` to register its concrete type, then with the persisted log ID when dispatching. Always return the same job type. Keep fields serializable and carry IDs rather than stores or closures. The selected type is registered automatically, so a real worker can decode it.

Add a native `JobOptions() queue.Options` method to customize retries, timeout or queue. `OH_DEAR_QUEUE`, when non-empty, overrides the job's default queue. The default job retries for ten minutes with ten-second queue backoff. `cfg.OhDear.Lifetime` independently expires logs based on event age, so retries never renew an old event.

## Profiles and task policy

The PHP package has no separate configurable profile class. `Config.Tasks` exposes its per-task policy settings. Callbacks run after environment defaults. Configure stores and factories here rather than registering another `*Monitor` service, because Laravel Go v0.1.0 resolves the first registered service of a type.
