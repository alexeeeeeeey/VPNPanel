package xray

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"vpnpanel/internal/metrics"
	"vpnpanel/internal/store"
)

func TestEarlyExitAndRecovery(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	if _, err = s.DB.Exec("INSERT INTO templates VALUES('a','A','server','{}'); INSERT INTO node_config VALUES(1,'a')"); err != nil {
		t.Fatal(err)
	}
	meter, err := metrics.NewProviderMeter(s.DB, true)
	if err != nil {
		t.Fatal(err)
	}
	r, err := NewRuntime(s.DB)
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(dir, "core")
	const script = `#!/bin/sh
[ "$2" = "-test" ] && exit 0
[ -f "$0.ready" ] || exit 23
exec sleep 60
`
	if err = os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); r.Run(ctx, s, binary, dir, &Collector{}, meter) }()
	defer func() { cancel(); <-done }()
	wait := func(state string) Status {
		t.Helper()
		until := time.Now().Add(3 * time.Second)
		for time.Now().Before(until) {
			st := r.Status()
			if st.State == state {
				return st
			}
			if state == "error" && st.State == "running" {
				t.Fatal("reported running before early exit")
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("want %s, got %+v", state, r.Status())
		return Status{}
	}
	if st := wait("error"); !strings.Contains(st.Error, "23") {
		t.Fatal(st)
	}
	if err = r.SetEnabled(ctx, false); err != nil {
		t.Fatal(err)
	}
	wait("disabled")
	if err = os.WriteFile(binary+".ready", nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err = r.SetEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	wait("starting")
	if st := wait("running"); st.Error != "" {
		t.Fatal(st)
	}
}
