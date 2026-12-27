package cluster

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"vpnpanel/internal/buildinfo"
	"vpnpanel/internal/config"
	"vpnpanel/internal/store"
	"vpnpanel/internal/subscription"
)

func newPanel(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	return s
}
func state(t *testing.T, s *store.Store) State {
	t.Helper()
	st, err := Load(s.DB)
	if err != nil {
		t.Fatal(err)
	}
	return st
}
func TestTransferLostReplyAndOfflineWorker(t *testing.T) {
	ctx := t.Context()
	leader, target, offline := newPanel(t), newPanel(t), newPanel(t)
	self, _ := leader.Identity()
	next, _ := target.Identity()
	other, _ := offline.Identity()
	if err := leader.SetNodeURL(ctx, "https://old.example"); err != nil {
		t.Fatal(err)
	}
	serve := func(s *store.Store) string {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.URL.Path = "/api/control"
			out, err := Receive(r, s, nil)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			json.NewEncoder(w).Encode(out)
		}))
		t.Cleanup(server.Close)
		return server.URL
	}
	p := Peer{next.ID, "next", serve(target)}
	q := Peer{other.ID, "other", serve(offline)}
	tx, err := leader.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = Lead(tx, self.ID); err != nil {
		t.Fatal(err)
	}
	for _, node := range []Peer{p, q} {
		if _, err = tx.Exec("INSERT INTO panel_nodes(id,name,url) VALUES(?,?,?)", node.ID, node.Name, node.URL); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = tx.Exec("INSERT INTO users(id,name,uuid,limited_uuid,sub_id) VALUES('u','Alice','m','l','sub')"); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	old := state(t, leader)
	if _, err = syncPeer(ctx, leader, old, q, false); err == nil {
		t.Fatal("unconfigured node accepted remote control")
	}
	if err = TrustLeader(offline.DB, old.LeaderPublic()); err != nil {
		t.Fatal(err)
	}
	if err = TrustLeader(target.DB, old.LeaderPublic()); err != nil {
		t.Fatal(err)
	}
	if _, err = syncPeer(ctx, leader, old, q, false); err != nil {
		t.Fatal(err)
	}
	if err = TrustLeader(offline.DB, old.LeaderPublic()); err == nil {
		t.Fatal("changed trust after joining")
	}
	if _, err = target.DB.Exec("INSERT INTO templates VALUES('local','Local','server','{}');INSERT INTO node_config VALUES(1,'local')"); err != nil {
		t.Fatal(err)
	}
	if err = target.AddTraffic(ctx, time.Now(), []store.TrafficDelta{{UserID: "u", LimitedUp: 15}}, nil); err != nil {
		t.Fatal(err)
	}
	if err = Transfer(ctx, leader, p.ID, "/wrong"); err == nil {
		t.Fatal("transfer accepted an unreachable base path")
	}
	if err = Transfer(ctx, leader, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	pending := state(t, leader)
	if pending.Writable() {
		t.Fatal("old leader still writable")
	}
	in, err := handoff(ctx, leader, pending)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = send(ctx, pending, p, in); err != nil {
		t.Fatal(err)
	}
	if _, err = target.DB.Exec("UPDATE users SET name='Bob'"); err != nil {
		t.Fatal(err)
	}
	if err = complete(ctx, leader, pending); err != nil {
		t.Fatal(err)
	}
	if state(t, leader).Role != "worker" || state(t, target).Role != "leader" {
		t.Fatal("wrong roles")
	}
	former, err := leader.Users(ctx)
	if err != nil || len(former) != 1 || former[0].QuotaLimited != 15 {
		t.Fatalf("usage lost before first reverse sync: %v %v", former, err)
	}
	former[0].LimitedBytes = 15
	body, err := config.Render(`{"clients":"&CLIENTS_LIMITED"}`, former)
	if err != nil || !bytes.Contains(body, []byte("[]")) {
		t.Fatalf("exhausted client re-enabled: %s %v", body, err)
	}
	head := httptest.NewRecorder()
	subscription.New(leader, subscription.Settings{Enabled: true, Path: "/sub"}).ServeHTTP(head, httptest.NewRequest("HEAD", "/sub/sub", nil))
	if got := head.Header().Get("Subscription-Userinfo"); got != "upload=15; download=0; total=0; expire=0" {
		t.Fatalf("usage lost in subscription: %s", got)
	}
	var n int
	if err = leader.DB.QueryRow("SELECT count(*) FROM panel_nodes").Scan(&n); err != nil || n != 0 {
		t.Fatal("retained peer registry")
	}
	if err = target.DB.QueryRow("SELECT count(*) FROM templates WHERE id='local'").Scan(&n); err != nil || n != 1 {
		t.Fatal("lost local Xray template")
	}
	if _, err = syncPeer(ctx, target, state(t, target), q, false); err != nil {
		t.Fatal(err)
	}
	users, err := offline.Users(ctx)
	if err != nil || len(users) != 1 || users[0].Name != "Bob" || users[0].QuotaLimited != 15 {
		t.Fatalf("wrong snapshot: %v %v", users, err)
	}
	if err = offline.AddTraffic(ctx, time.Now(), []store.TrafficDelta{{UserID: "u", LimitedDown: 7}}, nil); err != nil {
		t.Fatal(err)
	}
	sub := subscription.New(offline, subscription.Settings{Enabled: true, Path: "/sub"})
	w := httptest.NewRecorder()
	sub.ServeHTTP(w, httptest.NewRequest("HEAD", "/sub/sub", nil))
	if got := w.Header().Get("Subscription-Userinfo"); got != "upload=15; download=7; total=0; expire=0" {
		t.Fatalf("wrong subscription usage after transfer: %q", got)
	}
	// The leader only knows its own 15 bytes until the next exchange.
	if found, err := target.ResetLimited(ctx, "u", time.Now()); err != nil || !found {
		t.Fatal("failed to record quota reset", err)
	}
	if _, err = syncPeer(ctx, target, state(t, target), q, false); err != nil {
		t.Fatal(err)
	}
	if _, err = syncPeer(ctx, target, state(t, target), Peer{self.ID, "old", serve(leader)}, false); err != nil {
		t.Fatal(err)
	}
	former, err = leader.Users(ctx)
	if err != nil || len(former) != 1 || former[0].QuotaLimited != 7 {
		t.Fatalf("wrong usage after reverse sync: %v %v", former, err)
	}
	for _, panel := range []*store.Store{target, offline} {
		users, err := panel.Users(ctx)
		if err != nil || len(users) != 1 || users[0].QuotaLimited != 7 || users[0].TotalLimited != 22 {
			t.Fatalf("unexpected usage after reset and late delivery: %v %v", users, err)
		}
	}
	w = httptest.NewRecorder()
	sub.ServeHTTP(w, httptest.NewRequest("HEAD", "/sub/sub", nil))
	if got := w.Header().Get("Subscription-Userinfo"); got != "upload=0; download=7; total=0; expire=0" {
		t.Fatalf("wrong subscription usage after reset: %q", got)
	}
	if _, err = send(ctx, old, q, packet{Chain: old.Chain}); err == nil {
		t.Fatal("accepted obsolete leader")
	}
}

func TestSignatureBindsReceiverAndBody(t *testing.T) {
	s := newPanel(t)
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = Lead(tx, store.UUID()); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	st := state(t, s)
	req := httptest.NewRequest("PUT", "/api/runtime", bytes.NewBufferString("{}"))
	if err = st.Sign(req, "worker", "runtime"); err != nil {
		t.Fatal(err)
	}
	pub := st.Chain[0].Public
	if !Verify(req, "worker", pub) || Verify(req, "other", pub) {
		t.Fatal("recipient binding")
	}
	if !Remember(s.DB, req) || Remember(s.DB, req) {
		t.Fatal("replayed command")
	}
	req.Body = http.NoBody
	if Verify(req, "worker", pub) {
		t.Fatal("accepted tampered body")
	}
}

func TestFirstContactRequiresPinnedSigner(t *testing.T) {
	node := newPanel(t)
	self, _ := node.Identity()
	makeLeader := func() State {
		s := newPanel(t)
		if err := InitLeader(s.DB, store.UUID()); err != nil {
			t.Fatal(err)
		}
		return state(t, s)
	}
	leader, other := makeLeader(), makeLeader()
	if err := TrustLeader(node.DB, "not a public key"); err == nil {
		t.Fatal("invalid key accepted")
	}
	if err := TrustLeader(node.DB, leader.LeaderPublic()); err != nil {
		t.Fatal(err)
	}
	pinned := state(t, node)
	for _, signer := range []State{leader, other} {
		req := httptest.NewRequest("GET", "/api/status", nil)
		if err := signer.Sign(req, self.ID, "status"); err != nil {
			t.Fatal(err)
		}
		if pinned.Authorized(req, self.ID) != (signer.LeaderPublic() == leader.LeaderPublic()) {
			t.Fatal("unexpected status authorization")
		}
	}
	in := packet{Chain: other.Chain}
	req := httptest.NewRequest("POST", "/api/control", bytes.NewReader(serial(in)))
	if err := other.Sign(req, self.ID, "control"); err != nil {
		t.Fatal(err)
	}
	if _, err := Receive(req, node, nil); err == nil || state(t, node).Role != "standalone" {
		t.Fatal("accepted a different leader")
	}
}

func TestUpdateDeliveredOnlyAfterLeaderRestartUntilAcknowledged(t *testing.T) {
	leader, worker := newPanel(t), newPanel(t)
	self, _ := leader.Identity()
	node, _ := worker.Identity()
	if err := InitLeader(leader.DB, self.ID); err != nil {
		t.Fatal(err)
	}
	st := state(t, leader)
	if err := TrustLeader(worker.DB, st.LeaderPublic()); err != nil {
		t.Fatal(err)
	}
	delivered := make(chan string, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/api/control"
		out, err := Receive(r, worker, nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		delivered <- out.UpdateTo
		out.Metrics, _ = json.Marshal(map[string]string{"version": buildinfo.Version})
		json.NewEncoder(w).Encode(out)
	}))
	t.Cleanup(server.Close)
	peer := Peer{node.ID, "node", server.URL}
	if _, err := leader.DB.Exec("INSERT INTO panel_nodes(id,name,url) VALUES(?,?,?)", peer.ID, peer.Name, peer.URL); err != nil {
		t.Fatal(err)
	}
	sync := func(want string) {
		t.Helper()
		if _, err := syncPeer(t.Context(), leader, st, peer, false); err != nil {
			t.Fatal(err)
		}
		if len(delivered) == 0 {
			t.Fatal("no control packet")
		}
		for len(delivered) != 0 {
			if got := <-delivered; got != want {
				t.Fatalf("received version %q, want %q", got, want)
			}
		}
	}
	if _, err := leader.DB.Exec("INSERT INTO node_updates(id,version) VALUES(?, 'v999.0.0')", peer.ID); err != nil {
		t.Fatal(err)
	}
	sync("")
	if _, err := leader.DB.Exec("UPDATE node_updates SET version=?", buildinfo.Version); err != nil {
		t.Fatal(err)
	}
	sync(buildinfo.Version)
	sync("")
}
