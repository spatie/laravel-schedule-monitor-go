---
title: Testing
weight: 90
---

Run `go test -race ./...` to execute the tests and examples. Run `go vet ./...` for static checks and `go mod tidy -diff` to check dependency metadata. Format code with `gofmt -w .`.

Run `staticcheck ./...` for additional Go diagnostics. Install it with `go install honnef.co/go/tools/cmd/staticcheck@latest`.

Use the native event dispatcher to test your own monitor integration without running the scheduler:

```go
func finishTask(ctx context.Context) error {
	return event.Dispatch(ctx, schedule.TaskFinished{
		Result: schedule.Result{
			Task:     schedule.TaskInfo{Name: "daily-report"},
			Duration: 2 * time.Second,
		},
	})
}
```

Sync the test schedule before dispatching events. Use the application's context and time travel, not `context.Background()` or sleeps, for state and deadline assertions. Installation does not make a network request or mutate an Oh Dear monitor.
