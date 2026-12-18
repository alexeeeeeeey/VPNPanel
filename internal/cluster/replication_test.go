package cluster

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"vpnpanel/internal/store"
)

func TestReplicationSchedulesHealthyNeighborWhileAnotherIsBlocked(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	slowStarted := make(chan struct{}, 1)
	releaseSlow := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, _ *http.Request) {
		select {
		case slowStarted <- struct{}{}:
		default:
		}
		<-releaseSlow
	}))
	defer slow.Close()
	defer close(releaseSlow)
	healthy := make(chan struct{}, 1)
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(store.ReplicationRequest{Have: store.VersionVector{}})
		select {
		case healthy <- struct{}{}:
		default:
		}
	}))
	defer fast.Close()
	for _, peer := range []struct{ id, url string }{{"slow", slow.URL}, {"healthy", fast.URL}} {
		if _, err = s.DB.Exec("INSERT INTO panel_nodes(id,name,url,api_key) VALUES(?,?,?,'')", peer.id, peer.id, peer.url); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	done := make(chan struct{})
	go func() { defer close(done); Run(ctx, s) }()
	defer func() { cancel(); <-done }()
	select {
	case <-slowStarted:
	case <-ctx.Done():
		t.Fatal("slow neighbor was never contacted")
	}
	select {
	case <-healthy:
	case <-ctx.Done():
		t.Fatal("blocked neighbor stalled independent exchange")
	}
}

func TestExchangeRefreshesStaleSnapshotCheckpoint(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	origin := store.UUID()
	if _, err := s.DB.Exec("INSERT INTO replica_floor VALUES(?,10)", origin); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request store.ReplicationRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if snap := request.Page.Snapshot; snap != nil && snap.After > 2 {
			w.WriteHeader(http.StatusPreconditionFailed)
			return
		}
		if request.Page.Snapshot != nil || len(request.Page.Operations) > 0 {
			t.Error("expected empty page to refresh peer progress")
		}
		json.NewEncoder(w).Encode(store.ReplicationRequest{Have: store.VersionVector{origin: 2}})
	}))
	defer server.Close()
	p := replicationPeer{peer: Peer{ID: "test", URL: server.URL}, have: store.VersionVector{origin: 5}, delay: time.Second}
	run := func() error {
		have, busy, err := exchange(t.Context(), s, p.peer, p.have)
		p.finish(exchangeResult{state: &p, have: have, busy: busy, err: err})
		return err
	}
	if err := run(); err != store.ErrSnapshotAhead || p.have != nil {
		t.Fatalf("stale progress retained: %v, %v", p.have, err)
	}
	if err := run(); err != nil || p.have[origin] != 2 {
		t.Fatalf("refresh: %v, %v", p.have, err)
	}
}

func TestRetryAfterDoesNotDelayNextSuccessfulExchange(t *testing.T) {
	p := replicationPeer{delay: time.Second}
	start := time.Now()
	p.finish(exchangeResult{err: retryError{status: http.StatusTooManyRequests, after: retryDelay("90")}})
	if p.due.Before(start.Add(90 * time.Second)) {
		t.Fatal("ignored Retry-After")
	}
	p.finish(exchangeResult{busy: true})
	if p.due.After(time.Now().Add(2*time.Second)) || p.lastError != "" {
		t.Fatal("successful exchange retained the backoff")
	}
}
