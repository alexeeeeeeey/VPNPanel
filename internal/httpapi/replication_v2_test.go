package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"vpnpanel/internal/store"
)

func TestReplicationLearnsAndRelaysSenderContact(t *testing.T) {
	open := func() *store.Store {
		t.Helper()
		s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.DB.Close() })
		return s
	}
	receiver, neighbor := open(), open()
	sender := store.ReplicationContact{
		Identity: store.Identity{ID: store.UUID(), Name: "sender", URL: "https://sender.example/panel"},
		Key:      strings.Repeat("k", 32),
	}
	have, err := neighbor.ReplicationVector(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	body, err := json.Marshal(store.ReplicationRequest{Have: have, Sender: &sender})
	if err != nil {
		t.Fatal(err)
	}
	post := func() store.ReplicationRequest {
		t.Helper()
		w := httptest.NewRecorder()
		exchangeReplication(w, httptest.NewRequest(http.MethodPost, "/sync", bytes.NewReader(body)), receiver)
		var reply store.ReplicationRequest
		if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || w.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %v", w.Code, err)
		}
		return reply
	}
	reply := post()
	if err := neighbor.ApplyReplication(t.Context(), reply.Page); err != nil {
		t.Fatal(err)
	}
	var url, key string
	if err := neighbor.DB.QueryRow("SELECT url,api_key FROM panel_nodes WHERE id=?", sender.ID).Scan(&url, &key); err != nil {
		t.Fatal(err)
	}
	if url != sender.URL || key != sender.Key {
		t.Fatal("neighbor did not receive the sender's contact")
	}
	if _, err := receiver.DB.Exec("DELETE FROM panel_nodes WHERE id=?", sender.ID); err != nil {
		t.Fatal(err)
	}
	post()
	var count int
	if err := receiver.DB.QueryRow("SELECT COUNT(*) FROM panel_nodes WHERE id=?", sender.ID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted contact was restored: count=%d, err=%v", count, err)
	}
}

func TestIncrementalExchangeRetriesLostAcknowledgment(t *testing.T) {
	open := func(name string) *store.Store {
		t.Helper()
		s, err := store.Open(filepath.Join(t.TempDir(), name))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { s.DB.Close() })
		return s
	}
	a, b := open("a.db"), open("b.db")
	if _, err := a.DB.Exec("INSERT INTO templates VALUES('a','Sample','client','{}')"); err != nil {
		t.Fatal(err)
	}
	have, err := b.ReplicationVector(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	page, err := a.ReplicationChanges(t.Context(), have)
	if err != nil {
		t.Fatal(err)
	}
	clientHave, err := a.ReplicationVector(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	mountReplication(router, b)
	server := httptest.NewServer(router)
	defer server.Close()
	post := func(message store.ReplicationRequest) store.ReplicationRequest {
		t.Helper()
		body, err := json.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.URL+"/sync", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		response, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		var reply store.ReplicationRequest
		if err = json.NewDecoder(response.Body).Decode(&reply); err != nil || response.StatusCode != 200 {
			t.Fatalf("HTTP %d: %v", response.StatusCode, err)
		}
		return reply
	}
	message := store.ReplicationRequest{Have: clientHave, Page: page}
	_ = post(message)
	reply := post(message)
	if len(reply.Page.Operations) == 0 {
		t.Fatal("receiver's local identity should be missing on sender")
	}
	if err = a.ApplyReplication(t.Context(), reply.Page); err != nil {
		t.Fatal(err)
	}
	now, err := a.ReplicationVector(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	idle := post(store.ReplicationRequest{Have: now})
	if len(idle.Page.Operations) != 0 || idle.Page.Snapshot != nil {
		t.Fatalf("idle exchange sent data: %+v", idle.Page)
	}
	templates, err := b.Templates(t.Context())
	if err != nil || len(templates) != 1 || templates[0].ID != "a" {
		t.Fatalf("retry changed materialized data: %+v %v", templates, err)
	}
}

func TestExchangeRejectsSnapshotStartingBeyondProgress(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	snapshot := &store.SnapshotRange{Origin: store.UUID(), After: 5, Through: 10}
	body, err := json.Marshal(store.ReplicationRequest{Page: store.ReplicationPage{Snapshot: snapshot}})
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	exchangeReplication(w, httptest.NewRequest(http.MethodPost, "/sync", bytes.NewReader(body)), s)
	if w.Code != http.StatusPreconditionFailed {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	have, err := s.ReplicationVector(t.Context())
	if err != nil || have[snapshot.Origin] != 0 {
		t.Fatalf("unexpected checkpoint: %v, %v", have, err)
	}
}
