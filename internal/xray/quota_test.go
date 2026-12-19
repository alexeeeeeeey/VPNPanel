package xray

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"vpnpanel/internal/metrics"
	"vpnpanel/internal/store"
)

func TestProviderQuotaStopsSupervisorAndReleasesAssignment(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	meter, err := metrics.NewProviderMeter(s.DB, true)
	if err != nil {
		t.Fatal(err)
	}
	limit := int64(100)
	settings := metrics.ProviderSettings{Limit: limit, Direction: "both"}
	if _, err = meter.Configure(t.Context(), settings, &limit); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec("INSERT INTO node_config VALUES(1,'pending')"); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	runtime, err := NewRuntime(s.DB)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		defer close(done)
		runtime.Run(ctx, s, "unused", dir, &Collector{}, meter)
	}()
	defer func() { cancel(); <-done }()
	waitFor := func(state string) {
		t.Helper()
		until := time.Now().Add(2 * time.Second)
		for time.Now().Before(until) {
			status := runtime.Status()
			if status.State == state && status.TemplateID == "pending" {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("want %s with preserved assignment, got %+v", state, runtime.Status())
	}
	waitFor("quota_exceeded")
	if err := runtime.SetEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	waitFor("disabled")
	restored, err := NewRuntime(s.DB)
	if err != nil || restored.Status().Enabled {
		t.Fatal("manual stop lost", err)
	}
	if err := runtime.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	waitFor("quota_exceeded")
	settings.Limit = 0
	if _, err = meter.Configure(ctx, settings, nil); err != nil {
		t.Fatal(err)
	}
	waitFor("waiting")
}
