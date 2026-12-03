# Monitor scheduled tasks in Laravel Go

[![Latest version](https://img.shields.io/github/v/release/spatie/laravel-schedule-monitor-go?style=flat-square)](https://github.com/spatie/laravel-schedule-monitor-go/releases)
[![Tests](https://img.shields.io/github/actions/workflow/status/spatie/laravel-schedule-monitor-go/ci.yml?branch=main&style=flat-square)](https://github.com/spatie/laravel-schedule-monitor-go/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/spatie/laravel-schedule-monitor-go.svg)](https://pkg.go.dev/github.com/spatie/laravel-schedule-monitor-go)

This package will monitor your Laravel Go schedule. It writes an entry to a log table each time a scheduled task starts, finishes, fails or is skipped. Using the `list` command you can check when scheduled tasks have been executed.

This package can also sync your schedule with [Oh Dear](https://ohdear.app). Oh Dear can send you a notification whenever a scheduled task doesn't run on time or fails.

## Support us

[<img src="https://spatie.be/github-ad-image/laravel-schedule-monitor-go.jpg" alt="Support Spatie's open source work" width="419px" />](https://spatie.be/github-ad-click/laravel-schedule-monitor-go)

We invest a lot of resources into creating [best in class open source packages](https://spatie.be/open-source). You can support us by [buying one of our paid products](https://spatie.be/open-source/support-us).

We highly appreciate you sending us a postcard from your hometown, mentioning which of our package(s) you are using. You'll find our address on [our contact page](https://spatie.be/about-us). We publish all received postcards on [our virtual postcard wall](https://spatie.be/open-source/postcards).

## Installation

Requires Go 1.27 or newer and Laravel Go `go.laravel.com v0.1.0`.

```sh
go get github.com/spatie/laravel-schedule-monitor-go@v0.1.1
```

Install the package explicitly in `bootstrap/app.go`:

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

### Preparing the database

Register a database driver in your application, set `DATABASE_URL`, then run the package's registered migrations:

```sh
go run . migrate
go run . schedule-monitor:sync
```

Run `schedule-monitor:sync` every time you deploy your application. It removes obsolete tasks and their history. When Oh Dear is configured, it also replaces the monitor's remote cron checks. Use `--keep-old` to retain old tasks and only create missing remote checks.

## Usage

```sh
go run . schedule-monitor:list
```

Every named task in your native schedule is monitored automatically after sync:

```go
func Schedule(ctx context.Context, s *schedule.Schedule) {
	s.Command("reports:generate").Name("daily-report").Daily()
	s.Call("addition", func(context.Context) error { return nil }).Hourly()
}
```

Customize the grace time, exclude tasks or store output through package configuration:

```go
func configure(cfg *schedulemonitor.Config) {
	grace := 10 * time.Minute
	cfg.Tasks["daily-report"] = schedulemonitor.TaskOptions{
		Grace:       &grace,
		StoreOutput: true,
	}
	cfg.Tasks["local-maintenance"] = schedulemonitor.TaskOptions{LocalOnly: true}
	cfg.Tasks["unmonitored"] = schedulemonitor.TaskOptions{Ignore: true}
}
```

Pass this function to `schedulemonitor.New`. For output capture, also configure the native task's `SendOutputTo` or `AppendOutputTo`.

Set `OH_DEAR_API_TOKEN` and `OH_DEAR_MONITOR_ID`, then run `schedule-monitor:verify` followed by `schedule-monitor:sync` to enable Oh Dear. Pings use native queued jobs. Configure a dedicated queue with `OH_DEAR_QUEUE` and run its worker.

Models and ping jobs are replaceable through `Config.Store` and `Config.PingJob`. The selected job type is registered for workers. See [customization](docs/customization.md) for an example.

You can query `Task` and `LogItem` using Laravel's model API and load their relationships with `model.Load`.

### Unsupported methods and differences from PHP

The monitor cannot derive completion deadlines for tasks using `Between`, `UnlessBetween`, `When` or `Skip`. Their conditions can cause late status and Oh Dear alerts.

Laravel Go schedules run in UTC. Sub-minute tasks cannot be monitored. Scheduled jobs measure queue dispatch, not eventual worker completion. See [monitoring](docs/monitoring.md) for details.

See the [documentation](https://spatie.be/docs/laravel-schedule-monitor-go/v1/introduction).

## Testing

```sh
go test -race ./...
```

## Changelog

Please see [CHANGELOG](CHANGELOG.md) for more information on what has changed recently.

## Contributing

Please see [CONTRIBUTING](CONTRIBUTING.md) for details. Coding agents should read [AGENTS.md](AGENTS.md) and load the relevant skills in `.agents/skills/`.

## Security Vulnerabilities

Please review [our security policy](SECURITY.md) on how to report security vulnerabilities.

## Credits

- [Freek Van der Herten](https://github.com/freekmurze)
- [All Contributors](https://github.com/spatie/laravel-schedule-monitor-go/graphs/contributors)

## License

The MIT License (MIT). Please see [License File](LICENSE.md) for more information.
