# Changelog

## v0.1.1

- Declare `Task.LogItems` and `LogItem.Task` relationships for Laravel's `model.Load` API.
- Document default-model queries and the distinction from custom store tables.

## v0.1.0

- Monitor native Laravel Go scheduled tasks with persistent start, finish, failure and skip history.
- Sync, list, verify and prune through native console commands.
- Sync cron checks and send queued Oh Dear pings with retries, expiry and failure events.
- Replace task and log persistence and the serialized ping job through configuration.
- Document PHP behavior, customization and framework differences in `docs/`.
