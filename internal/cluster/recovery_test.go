package cluster

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"vpnpanel/internal/store"
)

func TestLocalRetentionAndPin(t *testing.T) {
	s := newPanel(t)
	now := time.Now().Unix()
	add := func(value byte, at int64) error {
		tx, err := s.DB.Begin()
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = retain(tx, bytes.Repeat([]byte{value}, 80), at); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := add(1, now); err != nil {
		t.Fatal(err)
	}
	if err := add(2, now+1); err == nil {
		t.Fatal("accepted rapid replacement")
	}
	for i := 1; i <= 8; i++ {
		if err := add(byte(i+1), now+int64(i*6*3600)); err != nil {
			t.Fatal(err)
		}
	}
	list, err := Archives(s.DB)
	if err != nil {
		t.Fatal(err)
	}
	oldest := list[len(list)-1]
	if oldest.Received != now || oldest.Expires < now+90*day {
		t.Fatal("lost monthly copy")
	}
	secret, _ := generate()
	owner, _ := secret.owner()
	if err = Configure(s, owner); err != nil {
		t.Fatal(err)
	}
	pin := Pin{ID: oldest.ID}
	if PinArchive(s, pin) == nil {
		t.Fatal("unsigned pin")
	}
	signer, _ := secret.signer()
	pin.Signature = ed25519.Sign(signer, []byte("vpnpanel/pin/v1/"+pin.ID))
	if err = PinArchive(s, pin); err != nil {
		t.Fatal(err)
	}
	if err = add(22, now+180*day); err != nil {
		t.Fatal(err)
	}
	list, err = Archives(s.DB)
	if err != nil || len(list) != 3 || !list[2].Pinned || list[1].Expires <= now+180*day {
		t.Fatalf("bad rollover: %+v %v", list, err)
	}
}

func TestOwnerRestoreAndRejectPreviousLeader(t *testing.T) {
	ctx := t.Context()
	head, worker := newPanel(t), newPanel(t)
	secret, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	owner, _ := secret.owner()
	if err = Configure(head, owner); err != nil {
		t.Fatal(err)
	}
	original := state(t, head)
	if err = TrustLeader(worker.DB, original.LeaderPublic()); err != nil {
		t.Fatal(err)
	}
	if _, err = head.DB.Exec(`INSERT INTO subscription_settings VALUES(1,'{"public_url":"https://old.example/sub","title":"Restored"}')`); err != nil {
		t.Fatal(err)
	}
	if _, err = worker.DB.Exec(`INSERT INTO subscription_settings VALUES(1,'{"public_url":"https://local.example/sub"}')`); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.URL.Path = "/api/control"
		out, err := Receive(r, worker, nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		json.NewEncoder(w).Encode(out)
	}))
	defer server.Close()
	self, _ := worker.Identity()
	peer := Peer{self.ID, "worker", server.URL}
	if _, err = head.DB.Exec("INSERT INTO panel_nodes(id,name,url) VALUES(?,?,?)", peer.ID, peer.Name, peer.URL); err != nil {
		t.Fatal(err)
	}
	if _, err = head.DB.Exec("INSERT INTO users(id,name,uuid,limited_uuid,sub_id) VALUES('u','Example','m','l','secret-sub')"); err != nil {
		t.Fatal(err)
	}
	sampled := time.Now()
	if err = head.AddTraffic(ctx, sampled, []store.TrafficDelta{{UserID: "u", LimitedUp: 7}}, nil); err != nil {
		t.Fatal(err)
	}
	if found, err := head.ResetLimited(ctx, "u", sampled); err != nil || !found {
		t.Fatalf("reset LIMITED before archive: found=%v err=%v", found, err)
	}
	now := time.Now().Unix()
	if err = createArchive(ctx, head, original, now); err != nil {
		t.Fatal(err)
	}
	if err = createArchive(ctx, head, original, now+int64(Interval()/time.Second)); err != nil {
		t.Fatal(err)
	}
	if list, _ := Archives(head.DB); len(list) != 1 {
		t.Fatal("duplicate archive for unchanged data")
	}
	if _, err = syncPeer(ctx, head, original, peer, false); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err = worker.DB.QueryRow("SELECT body FROM archives").Scan(&raw); err != nil {
		t.Fatal(err)
	}
	dump, err := readDump(raw)
	if err != nil || !bytes.Contains(serial(dump), []byte("secret-sub")) {
		t.Fatalf("cannot read signed archive without a key: %v", err)
	}
	wrong, _ := generate()
	if len(dump.Data) != 4 || dump.Data["limited_resets"] == nil || dump.Data["xray_usage"] != nil || bytes.Contains(serial(dump), serial(original.Private)) {
		t.Fatal("unexpected archive content")
	}
	dump.Created++
	forged, err := encodeDump(dump)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = RecoveryTarget(worker, forged, nil); err == nil {
		t.Fatal("accepted modified archive")
	}
	target, err := RecoveryTarget(worker, raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = signTarget(target, wrong); err == nil {
		t.Fatal("wrong owner")
	}
	altered := target
	altered.Archive = hash([]byte("other"))
	different, err := signTarget(altered, secret)
	if err != nil {
		t.Fatal(err)
	}
	if Restore(ctx, worker, different) == nil {
		t.Fatal("approval for another archive accepted")
	}
	approved, err := signTarget(target, secret)
	if err != nil {
		t.Fatal(err)
	}
	if state(t, worker).Role != "worker" {
		t.Fatal("became leader before approval")
	}
	if _, err = worker.DB.Exec("DELETE FROM users"); err != nil {
		t.Fatal(err)
	}
	corrupt := approved
	corrupt.Signature = bytes.Clone(approved.Signature)
	corrupt.Signature[0] ^= 1
	if Restore(ctx, worker, corrupt) == nil {
		t.Fatal("accepted tampered restore")
	}
	if err = Restore(ctx, worker, approved); err != nil {
		t.Fatal(err)
	}
	var upload int64
	if err = worker.DB.QueryRow("SELECT upload FROM limited_resets WHERE user_id='u' AND period=?", store.BillingPeriod(sampled)).Scan(&upload); err != nil || upload != 7 {
		t.Fatalf("restored LIMITED reset: upload=%d err=%v", upload, err)
	}
	var url, title string
	if err = worker.DB.QueryRow("SELECT body->>'public_url',body->>'title' FROM subscription_settings").Scan(&url, &title); err != nil || url != "https://local.example/sub" || title != "Restored" {
		t.Fatalf("restored subscription: url=%q title=%q err=%v", url, title, err)
	}
	if Restore(ctx, worker, approved) == nil {
		t.Fatal("replayed restore")
	}
	restored := state(t, worker)
	if !bytes.Equal(restored.Private.Public().(ed25519.PublicKey), target.Public) || bytes.Equal(restored.Private, original.Private) {
		t.Fatal("wrong signing key")
	}
	for _, public := range [][]byte{serial(approved), serial(target)} {
		for _, sensitive := range [][]byte{serial(restored.Private), serial(restored.Private.Seed()), serial(secret.Seed), []byte("secret-sub")} {
			if bytes.Contains(public, sensitive) {
				t.Fatal("private data in signing exchange")
			}
		}
	}
	if restored.Role != "leader" || restored.Protection.Reset.Epoch == 0 {
		t.Fatal("no recovery authority")
	}
	users, err := worker.Users(ctx)
	if err != nil || len(users) != 1 || users[0].SubID != "secret-sub" || users[0].QuotaLimited != 0 {
		t.Fatalf("unexpected restored users: %v", err)
	}
	if changed, err := original.authority(packet{Protection: restored.Protection, Chain: restored.Chain}); !changed || err != nil {
		t.Fatal("old leader did not accept reset")
	}
	if _, err = restored.authority(packet{Protection: state(t, head).Protection, Chain: state(t, head).Chain}); err == nil {
		t.Fatal("accepted stale authority")
	}
}
func TestRotationRequiresOldOwner(t *testing.T) {
	s := newPanel(t)
	first, _ := generate()
	second, _ := generate()
	a, _ := first.owner()
	b, _ := second.owner()
	if err := Configure(s, a); err != nil {
		t.Fatal(err)
	}
	if Configure(s, b) == nil {
		t.Fatal("accepted unsigned rotation")
	}
	signer, _ := first.signer()
	b.Authorization = ed25519.Sign(signer, b.rotation())
	if err := Configure(s, b); err != nil {
		t.Fatal(err)
	}
	if Configure(s, b) == nil {
		t.Fatal("accepted replayed rotation")
	}
}

func TestRecoveryDSN(t *testing.T) {
	for path, want := range map[string]string{
		"C:/node data/panel.db": "file:C:/node%20data/panel.db?mode=rw",
		"/data/#1%/panel.db":    "file:/data/%231%25/panel.db?mode=rw",
	} {
		if got := recoveryDSN(path); got != want {
			t.Errorf("recoveryDSN(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestConsoleRecoveryRoundTrip(t *testing.T) {
	t.Chdir(t.TempDir())
	run := func(args ...string) {
		t.Helper()
		if err := RecoveryCLI(args); err != nil {
			t.Fatalf("%s: %v", args[0], err)
		}
	}
	path := filepath.Join("node data", "panel.db")
	if err := os.Mkdir("node data", 0700); err != nil {
		t.Fatal(err)
	}
	if RecoveryCLI([]string{"list", "-db", path}) == nil {
		t.Fatal("missing DB accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created a database during recovery")
	}
	s, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	run("keygen")
	run("configure", "-db", path)
	s, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	if err = createArchive(t.Context(), s, state(t, s), time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	run("list", "-db", path)
	run("export", "-db", path)
	run("inspect", "-dump", "panel.vpn")
	raw, err := os.ReadFile("panel.vpn")
	if err != nil {
		t.Fatal(err)
	}
	run("pin", "-id", hash(raw))
	run("apply-pin", "-db", path)
	list, err := Archives(s.DB)
	if err != nil || len(list) != 1 || !list[0].Pinned {
		t.Fatalf("pin failed: %v %v", list, err)
	}
	run("target", "-db", path)
	if err = os.Remove("panel.vpn"); err != nil {
		t.Fatal(err)
	}
	run("sign")
	if err = s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	run("restore", "-db", path)
	if RecoveryCLI([]string{"restore", "-db", path}) == nil {
		t.Fatal("restore package reused")
	}
}
