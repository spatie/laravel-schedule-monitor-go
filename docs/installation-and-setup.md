---
title: Installation and setup
weight: 2
---

## Upgrading to v0.1.5

Upgrade Laravel Go to v0.7.0 with this package. Apply the [v0.6 and v0.7 migration steps](https://github.com/laravel/go-framework/blob/v0.7.0/docs/upgrade.md) in order. Check inferred table and resource parameter names, custom commands and jobs, and decimal comparisons before deploying.

Requires Go 1.27 or newer and Laravel Go `go.laravel.com v0.7.0`.

```sh
go get github.com/spatie/laravel-schedule-monitor-go@v0.1.5
```

Install the package explicitly. Installing the Go module alone does not activate it:

```go
import (
	"github.com/spatie/laravel-schedule-monitor-go"
	laravel "go.laravel.com"
)

func Options() laravel.Options {
	return laravel.Options{
		Packages: []laravel.Package{schedulemonitor.New()},
	}
}
```

## Preparing the database

Register your application's database driver and set `DATABASE_URL`. Package registration adds two migrations for `monitored_scheduled_tasks` and `monitored_scheduled_task_log_items`. Run them with the application's migration command:

```sh
go run . migrate
```

For custom models or tables, set `cfg.Migrations = false` and register your own migrations. Use separate tables from an existing PHP installation.

### Recovering from a failed MySQL or MariaDB installation

Before v0.1.3, the log table's generated foreign key name exceeded MySQL and MariaDB's 64-character limit. A failed migration may leave `monitored_scheduled_task_log_items` partly created because these databases commit schema changes immediately. After upgrading, check that table and back up any data before dropping it, then run `go run . migrate` again. Keep `monitored_scheduled_tasks` and its migration record. Installations whose migrations already succeeded need no schema changes.

## Publishing the config file

There is no file to publish in a compiled Go application. Pass callbacks to `New` to change typed settings after environment defaults:

```go
func configure(cfg *schedulemonitor.Config) {
	cfg.RetentionDays = 14
	cfg.DateFormat = "2006-01-02 15:04:05"
	cfg.Grace = 5 * time.Minute
	cfg.OhDear.Queue = "monitoring"
}
```

Pass this function to `schedulemonitor.New`. By default, logs are kept for 30 days and tasks get five minutes of grace.

| Variable | Default |
| --- | --- |
| `OH_DEAR_API_TOKEN` | Empty, remote sync disabled without a monitor ID |
| `OH_DEAR_MONITOR_ID` | `0`, local sync only |
| `OH_DEAR_QUEUE` | The application's default queue |
| `OH_DEAR_SEND_STARTING_PING` | `false` |
| `OH_DEAR_RETRY_DELAY_MS` | `10000` |
| `OH_DEAR_API_URL` | `https://ohdear.app/api` |
| `OH_DEAR_PING_ENDPOINT_URL` | Use each check's returned ping URL |
| `OH_DEAR_DEBUG_LOGGING` | `false` |

Your configuration callback can override these environment settings.

## Debugging failed pings

If you're experiencing timeouts or connection issues when pinging Oh Dear, enable debug logging:

```env
OH_DEAR_DEBUG_LOGGING=true
```

Each failed ping logs its duration, response status and log ID through `slog`. URLs, authorization headers and response bodies are not logged.

## Cleaning the database

The schedule monitor logs every start, finish, failure and skip. After a while the log table might become big. Schedule `schedule-monitor:prune` to delete logs older than `RetentionDays`. Logs with pending pings are kept until delivered or expired.

```go
func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Command("schedule-monitor:prune").Daily()
}
```

You may exclude the pruning task itself with `cfg.Tasks["schedule-monitor:prune"] = schedulemonitor.TaskOptions{Ignore: true}`.

## Syncing the schedule

Every time you deploy your application, execute:

```sh
go run . schedule-monitor:sync
```

This command syncs your schedule with the database and optionally Oh Dear. We highly recommend adding it to your deployment script. In a non-production environment, run it manually. Verify the result using `schedule-monitor:list`.

**Running sync without `--keep-old` removes obsolete local tasks and their logs. With Oh Dear configured, it replaces the selected monitor's cron checks, including checks outside this application.**

If you want to monitor cron tasks outside this application too, use `--keep-old` for non-destructive syncs. This only pushes new checks to Oh Dear. It does not update existing remote definitions or remove remote checks.
