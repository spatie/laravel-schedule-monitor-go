// Package migrations contains the default task and history schemas.
package migrations

import (
	"context"
	"go.laravel.com/db"
	"go.laravel.com/schema"
)

var All = []db.Migration{
	{Name: "2026_12_02_230000_create_monitored_scheduled_tasks", Run: func(ctx context.Context) error {
		return schema.Create(ctx, "monitored_scheduled_tasks", func(t *schema.Blueprint) {
			t.ID()
			t.String("name").Unique()
			t.String("type")
			t.String("cron_expression")
			t.String("timezone")
			t.BigInteger("grace_seconds")
			t.Text("ping_url").Nullable()
			t.String("last_terminal").Default("")
			for _, column := range []string{"last_started_at", "last_finished_at", "last_failed_at", "last_skipped_at", "last_pinged_at", "registered_on_oh_dear_at"} {
				t.Timestamp(column).Nullable()
			}
			t.Timestamp("created_at")
		})
	}},
	{Name: "2026_12_02_230001_create_monitored_scheduled_task_log_items", Run: func(ctx context.Context) error {
		return schema.Create(ctx, "monitored_scheduled_task_log_items", func(t *schema.Blueprint) {
			t.ID()
			// MySQL and MariaDB allow 64 characters, fewer than the conventional name, so this uses the PHP package's name.
			t.ForeignID("monitored_scheduled_task_id").Constrained().Name("fk_scheduled_task_id").CascadeOnDelete()
			t.String("type")
			t.JSON("meta")
			t.Boolean("pending").Default(false)
			t.Timestamp("created_at").Index()
		})
	}},
}
