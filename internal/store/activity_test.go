package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestActivitySnapshotScopedToSender(t *testing.T) {
	s := openReplica(t, filepath.Join(t.TempDir(), "activity.db"))
	ctx := t.Context()
	if err := s.AddTraffic(ctx, time.Now(), []TrafficDelta{{UserID: "u", MainUp: 11}}, nil); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	data, err := ReadSnapshot(ctx, tx, Activity, "")
	if err != nil {
		t.Fatal(err)
	}
	if data.Apply(ctx, tx, Activity, UUID()) == nil {
		t.Fatal("accepted a different node's counters")
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	summary, err := s.ActivitySummaries(ctx)
	if err != nil || summary["u"].TotalMain != 11 {
		t.Fatalf("local totals: %v %v", summary, err)
	}
}
