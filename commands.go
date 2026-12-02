package schedulemonitor

import (
	"context"
	"flag"
	"go.laravel.com/console"
)

type syncCommand struct{ keepOld bool }

func (*syncCommand) Name() string { return "schedule-monitor:sync" }
func (*syncCommand) Description() string {
	return "Sync the schedule with the database and configured Oh Dear monitor"
}
func (s *syncCommand) Flags(f *flag.FlagSet) {
	f.BoolVar(&s.keepOld, "keep-old", false, "Keep tasks no longer in the schedule and only create new remote checks")
}
func (s *syncCommand) Run(ctx context.Context, c *console.Console) error {
	if err := From(ctx).Sync(ctx, s.keepOld); err != nil {
		return err
	}
	c.Success("Successfully synced schedule.")
	return nil
}

type listCommand struct{}

func (*listCommand) Name() string        { return "schedule-monitor:list" }
func (*listCommand) Description() string { return "Display monitored scheduled tasks" }
func (*listCommand) Run(ctx context.Context, c *console.Console) error {
	m := From(ctx)
	statuses, err := m.Statuses(ctx)
	if err != nil {
		return err
	}
	rows := [][]string{}
	for _, status := range statuses {
		task := status.Task
		started, finished, failed, skipped := "-", "-", "-", "-"
		if task.LastStartedAt != nil {
			started = task.LastStartedAt.Format(m.cfg.DateFormat)
		}
		if task.LastFinishedAt != nil {
			finished = task.LastFinishedAt.Format(m.cfg.DateFormat)
		}
		if task.LastFailedAt != nil {
			failed = task.LastFailedAt.Format(m.cfg.DateFormat)
		}
		if task.LastSkippedAt != nil {
			skipped = task.LastSkippedAt.Format(m.cfg.DateFormat)
		}
		health := status.Health
		if health == "late" || health == "failed" {
			health = c.Paint(console.Error, health)
		}
		remote := "-"
		if task.PingURL != nil && *task.PingURL != "" {
			remote = "registered"
		}
		rows = append(rows, []string{task.Name, task.CronExpression, health, started, finished, failed, skipped, remote})
	}
	c.Table([]string{"Name", "Schedule (UTC)", "Status", "Started", "Finished", "Failed", "Skipped", "Oh Dear"}, rows)
	seen := map[string]bool{}
	for _, task := range m.schedule.Tasks() {
		if !m.monitors(ctx, task) {
			if task.Name == "" {
				c.Warn("An unnamed task is not monitored.")
			}
			continue
		}
		if seen[task.Name] {
			c.Warnf("Duplicate task name: %s", task.Name)
		}
		seen[task.Name] = true
		found := false
		for _, status := range statuses {
			if status.Task.Name == task.Name {
				found = true
				break
			}
		}
		if !found {
			c.Warnf("Ready for monitoring: %s. Run schedule-monitor:sync.", task.Name)
		}
	}
	return nil
}

type verifyCommand struct{}

func (*verifyCommand) Name() string        { return "schedule-monitor:verify" }
func (*verifyCommand) Description() string { return "Verify the Oh Dear connection" }
func (*verifyCommand) Run(ctx context.Context, c *console.Console) error {
	if err := From(ctx).Verify(ctx); err != nil {
		return err
	}
	c.Success("All ok! Run schedule-monitor:sync to sync your scheduled tasks with Oh Dear.")
	return nil
}

type pruneCommand struct{}

func (*pruneCommand) Name() string        { return "schedule-monitor:prune" }
func (*pruneCommand) Description() string { return "Delete old schedule monitor logs" }
func (*pruneCommand) Run(ctx context.Context, c *console.Console) error {
	count, err := From(ctx).Prune(ctx)
	if err != nil {
		return err
	}
	c.Successf("Deleted %d log items.", count)
	return nil
}
