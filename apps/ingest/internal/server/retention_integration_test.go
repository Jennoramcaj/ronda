package server

import (
	"context"
	"testing"
	"time"
)

// The events retention comes from instance_settings, set in the admin area,
// and ingest reads a change at its next key reload.
func TestIntegrationRetentionReadAtKeyReload(t *testing.T) {
	_, admin, db, keys := integrationHarness(t)
	ctx := context.Background()
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := keys.EventsRetention(); got != 30*24*time.Hour {
		t.Fatalf("retention %s, want the default 30 days", got)
	}
	t.Cleanup(func() { admin.Exec(ctx, `update instance_settings set events_days = 30`) })
	if _, err := admin.Exec(ctx, `update instance_settings set events_days = 45`); err != nil {
		t.Fatal(err)
	}
	if got := keys.EventsRetention(); got != 30*24*time.Hour {
		t.Errorf("retention %s before the reload", got)
	}
	if err := keys.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	if got := keys.EventsRetention(); got != 45*24*time.Hour {
		t.Errorf("retention %s after the reload, want 45 days", got)
	}
}
