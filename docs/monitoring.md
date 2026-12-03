---
title: Monitoring and Oh Dear
weight: 4
---

## Completion deadlines

A task is late when it has not finished by its expected run time plus grace. Monitoring starts when you first sync the task. A skipped run does not count as a successful completion. A failure remains visible until a later success.

## Queued delivery

Pings are sent through queued jobs. By default, each job makes up to three HTTP attempts, with ten seconds between attempts. Pending pings expire after ten minutes so an old completion does not make a task appear healthy.

If dispatch fails, the log keeps its pending ping. You can retry it from application code:

```go
func retryPing(ctx context.Context, logID int64) error {
	return schedulemonitor.From(ctx).Ping(ctx, logID)
}
```

There is no automatic sweep of pending pings. Do not retry an entry while a worker is already delivering it.

## Unsupported methods

The monitor cannot determine completion deadlines for tasks using these methods:

- `Between`
- `UnlessBetween`
- `When`
- `Skip`

These tasks still produce skip history, but their conditions can cause late status and Oh Dear alerts. Use a cron expression that matches the expected runs instead.

Laravel Go schedules run in UTC. Sub-minute tasks cannot be monitored. Scheduled jobs measure dispatch to the queue, not eventual worker completion. Memory metrics describe the Go process heap, not isolated per-task memory.

## Third party scheduled task monitors

When scheduled tasks do not run properly, a task that sends notifications would probably not run either. That is why this package does not send notifications by itself.

These services can notify you when scheduled tasks do not run properly:

- [Oh Dear](https://ohdear.app)
- [thenping.me](https://thenping.me)
- [Healthchecks.io](https://healthchecks.io)
- [Cronitor](https://cronitor.io)
- [Cronhub](https://cronhub.io)
- [Dead Man's Snitch](https://deadmanssnitch.com)
- [CronAlarm](https://www.cronalarm.com)
- [PushMon](https://www.pushmon.com)

Oh Dear has built-in integration. Other services need an application-owned integration.
