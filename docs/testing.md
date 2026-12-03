---
title: Testing
weight: 90
---

Run `go test -race ./...` to execute the tests and examples. Run `go vet ./...` for static checks and `go mod tidy -diff` to check dependency metadata. Format code with `gofmt -w .`.

Run `staticcheck ./...` for additional Go diagnostics. Install it with `go install honnef.co/go/tools/cmd/staticcheck@latest`.

The suite uses isolated Laravel test applications and real SQLite. It exercises native lifecycle events, status deadlines, destructive and keep-old sync, output capture, pruning and cancellation. HTTP tests use local servers rather than live Oh Dear credentials.

The database-queue worker tests serialize both the default ping job and an application-owned replacement. The custom store test writes application model fields and then reads and acknowledges the same log through the worker.

Relationship tests query the default models and load task logs and their parent task through `model.Load`, with separate tasks to verify association by foreign key.

Use the native event dispatcher to test your own monitor integration without running the scheduler:

```go
err := event.Dispatch(client.Context(), schedule.TaskFinished{
    Result: schedule.Result{
        Task: schedule.TaskInfo{Name: "daily-report"},
        Duration: 2 * time.Second,
    },
})
```

Sync the test schedule before dispatching events. Use the application's context and time travel, not `context.Background()` or sleeps, for state and deadline assertions. Installation does not make a network request or mutate an Oh Dear monitor.
