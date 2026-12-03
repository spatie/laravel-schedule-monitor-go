---
title: Usage
weight: 3
---

To monitor your schedule, first run `schedule-monitor:sync`. This command reads the native application schedule and creates an entry for each named task in `monitored_scheduled_tasks`.

```sh
go run . schedule-monitor:sync
go run . schedule-monitor:list
```

The list shows when each task last started, finished, failed or was skipped. Give each task a unique name.

Each event creates a log item with metrics in its `meta` JSON column. Read history through the configured store:

```go
func taskLogs(ctx context.Context) ([]schedulemonitor.LogItem, error) {
	return schedulemonitor.From(ctx).Logs(ctx, "daily-report")
}

func taskStatuses(ctx context.Context) ([]schedulemonitor.Status, error) {
	return schedulemonitor.From(ctx).Statuses(ctx)
}
```

Pass the request, job or command context. History is newest first. For model queries and relationships, see [customization](customization.md).

## Naming tasks

Schedule monitor uses the native task's final name. Commands use their command line by default, jobs use their type name, and `Call` takes a name. Use `Name` to set a custom name:

```go
func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Command("reports:generate").Name("daily-report").Daily()
	s.Call("addition", func(context.Context) error { return nil }).Hourly()
}
```

When you change a name, the next destructive sync removes the old monitor and its logs and creates a new monitor. `--keep-old` retains the old monitor.

## Setting a grace time

The list marks a task late when its first expected successful completion plus grace is in the past. Grace is the time a task normally needs to finish. By default each task gets five minutes.

```go
func configureGrace(cfg *schedulemonitor.Config) {
	grace := 10 * time.Minute
	cfg.Tasks["daily-report"] = schedulemonitor.TaskOptions{Grace: &grace}
}
```

A pointer to zero grants no grace. A nil pointer uses `cfg.Grace`. Pass this function to `schedulemonitor.New` and sync after changing grace.

## Ignoring scheduled tasks

You can avoid monitoring a scheduled task by setting `Ignore` in the configuration callback.

```go
func configureIgnoredTasks(cfg *schedulemonitor.Config) {
	cfg.Tasks["local-maintenance"] = schedulemonitor.TaskOptions{Ignore: true}
}
```

Ignored tasks are not synced or logged. A destructive sync removes an old monitor if the task is now ignored.

## Storing output in the database

You can store command output by setting `StoreOutput` in the configuration callback.

```go
func configureOutput(cfg *schedulemonitor.Config) {
	cfg.Tasks["daily-report"] = schedulemonitor.TaskOptions{StoreOutput: true}
}
```

Also configure the native task with `SendOutputTo("storage/logs/report.log")` or `AppendOutputTo`. The directory must exist. Output is stored in the `output` key of the log's `meta` column. It is not sent to Oh Dear.

## Multitenancy

If your application adds tenant-aware queue middleware, make sure the ping job and store use the central database connection. PHP's `not_tenant_aware_jobs` setting does not apply to Laravel Go.

## Getting notified when a scheduled task doesn't finish in time

This package can sync your schedule with [Oh Dear](https://ohdear.app). Set `OH_DEAR_API_TOKEN` and `OH_DEAR_MONITOR_ID`, then verify them:

```sh
go run . schedule-monitor:verify
go run . schedule-monitor:sync
```

After that, `list` shows which tasks are registered with Oh Dear. Its notifications work outside your scheduler, so it can alert you even when the scheduler stops running.

Pings run through native queued jobs. Use a dedicated queue to avoid false positives caused by queue delays. Set `OH_DEAR_QUEUE=monitoring`, configure a non-sync connection and run:

```sh
go run . queue:work --queue=monitoring
```

For a database queue, add Laravel's `queue.CreateTables` migration. Sync queues send pings inline. Oh Dear uses the task's configured grace time to decide when a task is late.

## Disabling Oh Dear for individual tasks

To monitor a task locally but not at Oh Dear, set `LocalOnly` in the configuration callback.

```go
func configureLocalTasks(cfg *schedulemonitor.Config) {
	cfg.Tasks["local-maintenance"] = schedulemonitor.TaskOptions{LocalOnly: true}
}
```

Sync after changing this setting. A `--keep-old` sync does not delete an existing remote check. Remove that check manually or run a full sync.

## Customizing the Oh Dear ping job

By default, the package dispatches `schedulemonitor.PingOhDearJob` to send pings. Use `Config.PingJob` to replace it with your own job. See [customization](customization.md) for an example.
