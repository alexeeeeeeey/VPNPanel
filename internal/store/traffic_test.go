package store

import (
	"path/filepath"
	"slices"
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
		month, err := s.Traffic(ctx, now, "30d", "", "one")
		if err != nil {
			t.Fatal(err)
		}
		if len(month.Points) != 720 || month.Points[718] != [4]int64{11, 0, 0, 0} || month.Points[719] != [4]int64{0, 0, 0, 17} {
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

func openReplica(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	return s
}

func TestTrafficSourcesWithoutRegistry(t *testing.T) {
	s := openReplica(t, filepath.Join(t.TempDir(), "history.db"))
	now := time.Now().Truncate(time.Hour)
	ctx := t.Context()
	if _, err := s.DB.Exec("INSERT INTO traffic_history VALUES('remote',1,3600,?,'one',5,0,0,0)", now.Unix()); err != nil {
		t.Fatal(err)
	}
	series, err := s.Traffic(ctx, now, "24h", "remote", "")
	if err != nil || len(series.Nodes) != 2 || !slices.Contains(series.Nodes, "remote") || series.Points[23][0] != 5 {
		t.Fatal(series, err)
	}
	later := now.AddDate(0, 0, 32)
	if err = s.PublishTraffic(ctx, later); err != nil {
		t.Fatal(err)
	}
	series, err = s.Traffic(ctx, later, "24h", "", "")
	if err != nil || len(series.Nodes) != 1 || series.Nodes[0] == "remote" {
		t.Fatal(series.Nodes, err)
	}
}
