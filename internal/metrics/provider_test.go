package metrics

import (
	"path/filepath"
	"testing"
	"time"

	"vpnpanel/internal/store"
)

func TestProviderCountsInterfaceAndDirectionAcrossOutages(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, moscow)
	var s providerCheckpoint
	s.Direction = "tx"
	s.Interface = "eth0"
	s.Limit = 150
	s.sample(now, "boot", map[string][2]uint64{"eth0": {500, 1000}})
	s.sample(now.Add(time.Second), "boot", nil)
	s.sample(now.Add(2*time.Second), "boot", map[string][2]uint64{"eth0": {950, 1140}, "tun0": {2000, 3000}})
	if s.Used != 140 || s.blocked() {
		t.Fatalf("unexpected usage: %+v", s)
	}
	s.sample(now.Add(3*time.Second), "boot", map[string][2]uint64{"eth0": {1, 10}})
	if s.Used != 150 || !s.blocked() {
		t.Fatalf("counter reset did not reach limit: %+v", s)
	}
	s.sample(now.Add(4*time.Second), "reboot", map[string][2]uint64{"eth0": {25, 30}})
	if s.Used != 180 {
		t.Fatalf("new boot usage = %d", s.Used)
	}
}

func TestProviderMonthlyResetClampsToLastDay(t *testing.T) {
	for _, year := range []int{2024, 2026} {
		start := time.Date(year, time.March, 0, 0, 0, 0, 0, moscow)
		var s providerCheckpoint
		s.ResetDay = 31
		s.Direction = "both"
		s.Used = 100
		s.Limit = 100
		read := func(now time.Time, value uint64) {
			s.sample(now.UTC(), "boot", map[string][2]uint64{"eth0": {value, value}, "eth1": {value, value}})
		}
		read(start.Add(-time.Second), 100)
		if !s.blocked() {
			t.Fatal("reset too early")
		}
		read(start, 105)
		if s.blocked() || s.Used != 0 || s.Since != start.Unix() {
			t.Fatalf("reset at %v: %+v", start, s)
		}
		read(start.Add(time.Minute), 115)
		if s.Used != 40 {
			t.Fatalf("unexpected new period usage %d", s.Used)
		}
		read(time.Date(year, time.March, 30, 23, 59, 59, 0, moscow), 120)
		if s.Used != 60 {
			t.Fatal("short February changed March billing day")
		}
	}
}

func TestProviderCorrectionPersistsAndWakesSupervisor(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	m, err := NewProviderMeter(s.DB, true)
	if err != nil {
		t.Fatal(err)
	}
	settings := ProviderSettings{Limit: 1024, Direction: "both"}
	used := int64(1024)
	status, err := m.Configure(t.Context(), settings, &used)
	if err != nil || !status.Blocked || status.Used != used {
		t.Fatalf("correction: %+v %v", status, err)
	}
	select {
	case <-m.Changed():
	default:
		t.Fatal("missing limit notification")
	}
	m, err = NewProviderMeter(s.DB, true)
	if err != nil || !m.Blocked() {
		t.Fatalf("lost block on restart: %v", err)
	}
	settings.Limit = 0
	status, err = m.Configure(t.Context(), settings, nil)
	if err != nil || status.Blocked || status.Used < used {
		t.Fatalf("removing limit overwrote usage: %+v %v", status, err)
	}
	select {
	case <-m.Changed():
	default:
		t.Fatal("missing resume notification")
	}
	used = 0
	status, err = m.Configure(t.Context(), settings, &used)
	if err != nil || status.Used != 0 {
		t.Fatalf("manual reset: %+v %v", status, err)
	}
	var count int
	if err = s.DB.QueryRow("SELECT COUNT(*) FROM xray_usage").Scan(&count); err != nil || count != 0 {
		t.Fatal("provider correction changed user accounting")
	}
}
