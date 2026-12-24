package store

import (
	"path/filepath"
	"strconv"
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

func TestActivityRetention(t *testing.T) {
	s := openReplica(t, filepath.Join(t.TempDir(), "retention.db"))
	ctx := t.Context()
	now := time.Now()
	var ips []IPObservation
	for i := 0; i < 101; i++ {
		at := now.Add(time.Duration(i) * time.Second)
		key := strconv.Itoa(i)
		ips = append(ips, IPObservation{"u", "main", "192.0.2." + key, at.Unix()})
		if err := s.RecordSubscription(ctx, "u", at, SubscriptionDevice{HWID: key}); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.AddTraffic(ctx, now, []TrafficDelta{{UserID: "u", MainUp: 12}}, ips); err != nil {
		t.Fatal(err)
	}
	for table, want := range map[string]int{"xray_ips": 100, "subscription_devices": 50} {
		var count int
		var oldest int64
		if err := s.DB.QueryRow("SELECT count(*),min(last_seen_at) FROM "+table).Scan(&count, &oldest); err != nil || count != want || oldest != now.Unix()+int64(101-want) {
			t.Fatalf("%s: %d %d %v", table, count, oldest, err)
		}
	}
	if err := s.PruneActivity(ctx, now.Add(31*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := s.DB.QueryRow("SELECT (SELECT count(*) FROM xray_ips)+(SELECT count(*) FROM subscription_devices)").Scan(&left); err != nil || left != 0 {
		t.Fatalf("remaining: %d %v", left, err)
	}
	stats, err := s.ActivitySummaries(ctx)
	if err != nil || stats["u"].TotalMain != 12 {
		t.Fatalf("traffic: %v %v", stats, err)
	}
}
