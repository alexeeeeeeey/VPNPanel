package store

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestTrafficWindowsAndPublication(t *testing.T) {
	ctx := t.Context()
	s := openReplica(t, filepath.Join(t.TempDir(), "traffic.db"))
	// 00:10 in Moscow, ten minutes into a new billing month.
	now := time.Date(2026, 1, 31, 21, 10, 0, 0, time.UTC)
	before := now.Add(-15 * time.Minute)
	old := now.AddDate(0, 0, -32)
	add := func(at time.Time, d TrafficDelta, id string) {
		t.Helper()
		if err := s.AddTrafficBatch(ctx, at, []TrafficDelta{d}, id); err != nil {
			t.Fatal(err)
		}
	}
	publish := func() {
		t.Helper()
		if err := s.PublishTraffic(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	add(old, TrafficDelta{UserID: "one", MainDown: 500}, "old")
	add(before, TrafficDelta{UserID: "one", MainUp: 11}, "first")
	publish()
	add(now, TrafficDelta{UserID: "one", LimitedDown: 17}, "second")
	add(now, TrafficDelta{UserID: "one", LimitedDown: 17}, "second")
	add(now, TrafficDelta{UserID: "two", LimitedUp: 9}, "third")
	check := func() {
		t.Helper()
		month, err := s.Traffic(ctx, now, "31d", "", "one")
		if err != nil {
			t.Fatal(err)
		}
		if len(month.Points) != 744 || month.Points[742] != [4]int64{11, 0, 0, 0} || month.Points[743] != [4]int64{0, 0, 0, 17} {
			t.Fatal("wrong hourly totals across midnight")
		}
		year, err := s.Traffic(ctx, now, "365d", "", "")
		if err != nil {
			t.Fatal(err)
		}
		if len(year.Points) != 365 || year.Start+364*86400 != now.Unix()-600 || year.Points[332][1] != 500 || year.Points[363][0] != 11 || year.Points[364] != [4]int64{0, 0, 9, 17} {
			t.Fatal("wrong daily totals or period boundary")
		}
	}
	check()
	publish()
	publish()
	check()
	var expired int
	if err := s.DB.QueryRow("SELECT count(*) FROM traffic_history WHERE step=3600 AND bucket<?", before.Truncate(time.Hour).Unix()).Scan(&expired); err != nil || expired != 0 {
		t.Fatalf("expired hours %d: %v", expired, err)
	}
}

func TestTrafficRetryAndRelay(t *testing.T) {
	a := openReplica(t, filepath.Join(t.TempDir(), "a.db"))
	b := openReplica(t, filepath.Join(t.TempDir(), "b.db"))
	c := openReplica(t, filepath.Join(t.TempDir(), "c.db"))
	ctx := t.Context()
	now := time.Now()
	id, err := a.Identity()
	if err != nil {
		t.Fatal(err)
	}
	publish := func(s *Store, n int64) {
		t.Helper()
		if err := s.AddTraffic(ctx, now, []TrafficDelta{{UserID: "one", MainUp: n}}, nil); err != nil {
			t.Fatal(err)
		}
		if err := s.PublishTraffic(ctx, now); err != nil {
			t.Fatal(err)
		}
	}
	publish(a, 10)
	first, err := a.ReplicationChanges(ctx, VersionVector{})
	if err != nil || len(first.Traffic) == 0 {
		t.Fatalf("missing traffic page: %v", err)
	}
	if err = b.ApplyReplication(ctx, first); err != nil {
		t.Fatal(err)
	}
	publish(a, 5)
	publish(b, 20)
	replicate(t, a, b)
	if err = b.ApplyReplication(ctx, first); err != nil {
		t.Fatal(err)
	}
	replicate(t, b, c)
	replicate(t, c, a)
	for _, s := range []*Store{a, b, c} {
		for node, want := range map[string]int64{"": 35, id.ID: 15} {
			series, err := s.Traffic(ctx, now, "24h", node, "one")
			if err != nil || len(series.Points) != 24 || series.Points[23][0] != want {
				t.Fatalf("traffic for %q: want %d, err %v", node, want, err)
			}
		}
	}
}

func TestTrafficPageLimitAndCheckpoint(t *testing.T) {
	ctx := t.Context()
	a := openReplica(t, filepath.Join(t.TempDir(), "a.db"))
	b := openReplica(t, filepath.Join(t.TempDir(), "b.db"))
	now := time.Now()
	// Each non-empty hour produces an hourly and a daily row.
	deltas := make([]TrafficDelta, trafficPageLimit/2+1)
	for i := range deltas {
		deltas[i] = TrafficDelta{UserID: fmt.Sprint(i), MainDown: 1}
	}
	if err := a.AddTraffic(ctx, now, deltas, nil); err != nil {
		t.Fatal(err)
	}
	if err := a.PublishTraffic(ctx, now); err != nil {
		t.Fatal(err)
	}
	first, err := a.ReplicationChanges(ctx, VersionVector{})
	if err != nil || !first.More || len(first.Traffic) != 1 || len(first.Traffic[0].Rows) != trafficPageLimit {
		t.Fatalf("missing first page: %v", err)
	}
	replicate(t, a, b)
	year, err := b.Traffic(ctx, now, "365d", "", "")
	if err != nil || year.Points[364][1] != int64(len(deltas)) {
		t.Fatalf("lost page: %v", err)
	}
}
