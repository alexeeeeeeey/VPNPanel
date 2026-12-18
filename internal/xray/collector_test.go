package xray

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"vpnpanel/internal/store"
)

func TestCounterValueProtobufJSON(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want int64
	}{{"", 0}, {"0", 0}, {`"0"`, 0}, {"123", 123}, {`"123"`, 123}} {
		value, err := counterValue(json.RawMessage(tc.raw))
		if err != nil || value != tc.want {
			t.Fatalf("counter %q = %d, %v; want %d", tc.raw, value, err, tc.want)
		}
	}
	for _, raw := range []string{"-1", `"oops"`, "null"} {
		if _, err := counterValue(json.RawMessage(raw)); err == nil {
			t.Fatalf("accepted invalid counter %q", raw)
		}
	}
}

func TestTrafficRetryAfterFailedWriteAndLostAcknowledgment(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	if _, err := s.DB.Exec("CREATE TRIGGER fail_write BEFORE INSERT ON xray_usage BEGIN SELECT RAISE(ABORT,'write failed'); END"); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 31, 20, 59, 0, 0, time.UTC)
	batch := &trafficBatch{id: store.UUID(), at: at, deltas: []store.TrafficDelta{{UserID: "user", LimitedDown: 57}}}
	c := &Collector{pending: batch}
	if err := c.flush(t.Context(), s); err == nil {
		t.Fatal("write unexpectedly succeeded")
	}
	if _, err := s.DB.Exec("DROP TRIGGER fail_write"); err != nil {
		t.Fatal(err)
	}
	if err := c.flush(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if c.pending != nil {
		t.Fatal("successful retry left pending counters")
	}
	var total int64
	read := func(want int64) {
		t.Helper()
		if err := s.DB.QueryRow("SELECT limited_down FROM xray_usage WHERE period='2026-01' AND user_id='user'").Scan(&total); err != nil || total != want {
			t.Fatalf("traffic = %d, want %d, err = %v", total, want, err)
		}
	}
	read(57)
	c.pending = batch
	if err := c.flush(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	read(57)
	c.pending = &trafficBatch{id: store.UUID(), at: at, deltas: batch.deltas}
	if err := c.flush(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	read(114)
}
