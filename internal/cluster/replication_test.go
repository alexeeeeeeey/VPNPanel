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
