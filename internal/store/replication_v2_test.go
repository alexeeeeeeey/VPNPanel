package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestReplicationV2MigratesExistingSQLiteData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "existing.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE users (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, uuid TEXT NOT NULL UNIQUE,
 limited_uuid TEXT NOT NULL UNIQUE, enabled INTEGER NOT NULL DEFAULT 1
 );
 INSERT INTO users VALUES('existing','Existing user','existing-main','existing-limited',1);`)
	closeErr := db.Close()
	if err != nil || closeErr != nil {
		t.Fatalf("legacy fixture: %v %v", err, closeErr)
	}
	a := openReplica(t, path)
	original, err := a.Users(t.Context())
	if err != nil || len(original) != 1 || original[0].UUID != "existing-main" || original[0].SubID == "" {
		t.Fatalf("migration changed existing user: %+v %v", original, err)
	}
	b := openReplica(t, filepath.Join(t.TempDir(), "new.db"))
	replicate(t, a, b)
	migrated, err := b.Users(t.Context())
	if err != nil || len(migrated) != 1 || migrated[0] != original[0] {
		t.Fatalf("migrated user did not replicate: %+v %v", migrated, err)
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

func TestReplicationV2RelaysNodeNameAndURL(t *testing.T) {
	dir := t.TempDir()
	owner := openReplica(t, filepath.Join(dir, "owner.db"))
	relay := openReplica(t, filepath.Join(dir, "relay.db"))
	neighbor := openReplica(t, filepath.Join(dir, "neighbor.db"))
	self, err := owner.Identity()
	if err != nil {
		t.Fatal(err)
	}
	replicaExec(t, owner, "UPDATE node_identity SET name=?,url=? WHERE singleton=1", "France", "https://fr.example/panel")
	replicaExec(t, relay, "INSERT INTO panel_nodes(id,name,url,api_key) VALUES(?,?,?,?)", self.ID, "Old name", "https://old.example/panel", "key")

	check := func(s *Store, wantName, wantURL string) {
		t.Helper()
		var name, url, key string
		err := s.DB.QueryRow("SELECT name,url,api_key FROM panel_nodes WHERE id=?", self.ID).Scan(&name, &url, &key)
		if err != nil || name != wantName || url != wantURL || key != "key" {
			t.Fatalf("contact has name %q and URL %q, err=%v", name, url, err)
		}
	}
	replicate(t, owner, relay)
	replicate(t, relay, neighbor)
	check(neighbor, "France", "https://fr.example/panel")

	replicaExec(t, owner, "UPDATE node_identity SET name=?,url=? WHERE singleton=1", "Paris", "https://paris.example/panel")
	replicate(t, owner, relay)
	replicate(t, relay, neighbor)
	check(relay, "Paris", "https://paris.example/panel")
	check(neighbor, "Paris", "https://paris.example/panel")
}

func TestReplicationV2TrafficAndDeferredAssignment(t *testing.T) {
	a := openReplica(t, filepath.Join(t.TempDir(), "a.db"))
	b := openReplica(t, filepath.Join(t.TempDir(), "b.db"))
	c := openReplica(t, filepath.Join(t.TempDir(), "c.db"))
	replicaUser(t, a, "user", "sub")
	replicaExec(t, a, "INSERT INTO templates VALUES('server','Sample','server','{}')")
	replicaExec(t, b, "INSERT INTO node_config VALUES(1,'server')")
	at := time.Now()
	if err := a.AddTraffic(t.Context(), at, []TrafficDelta{{UserID: "user", LimitedUp: 10}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := b.AddTraffic(t.Context(), at, []TrafficDelta{{UserID: "user", LimitedDown: 20}}, nil); err != nil {
		t.Fatal(err)
	}
	replicate(t, b, c)
	replicate(t, a, c)
	replicate(t, a, c)
	replicate(t, c, b)
	for _, s := range []*Store{b, c} {
		users, err := s.Users(t.Context())
		if err != nil || len(users) != 1 || users[0].QuotaLimited != 30 {
			t.Fatalf("incorrect traffic after relay: %+v %v", users, err)
		}
	}
	var ready bool
	if err := b.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM node_config JOIN templates ON template_id=templates.id)").Scan(&ready); err != nil || !ready {
		t.Fatalf("deferred reference did not resolve: %v %v", ready, err)
	}
	var owned bool
	if err := c.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM node_config)").Scan(&owned); err != nil || owned {
		t.Fatalf("foreign assignment projected: %v %v", owned, err)
	}
}

func replicaExec(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	if _, err := s.DB.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func replicate(t *testing.T, from, to *Store) {
	t.Helper()
	for i := 0; i < 100; i++ {
		have, err := to.ReplicationVector(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		page, err := from.ReplicationChanges(t.Context(), have)
		if err != nil {
			t.Fatal(err)
		}
		if err = to.ApplyReplication(t.Context(), page); err != nil {
			t.Fatal(err)
		}
		if !page.More {
			return
		}
	}
	t.Fatal("replication did not reach checkpoint")
}

func replicaUser(t *testing.T, s *Store, id, sub string) {
	t.Helper()
	replicaExec(t, s, "INSERT INTO users(id,name,uuid,limited_uuid,enabled,sub_id) VALUES(?,?,?,?,1,?)", id, id, id+"-main", id+"-limited", sub)
}

func TestReplicationV2PartitionAndTransitiveMerge(t *testing.T) {
	a := openReplica(t, filepath.Join(t.TempDir(), "a.db"))
	b := openReplica(t, filepath.Join(t.TempDir(), "b.db"))
	c := openReplica(t, filepath.Join(t.TempDir(), "c.db"))
	replicaUser(t, a, "user", "sub")
	replicate(t, a, b)
	replicate(t, b, c)
	replicaExec(t, a, "UPDATE users SET name='updated' WHERE id='user'")
	replicaExec(t, c, "UPDATE users SET limited_bytes=42 WHERE id='user'")
	replicate(t, a, b)
	replicate(t, c, b)
	replicate(t, b, a)
	replicate(t, b, c)
	for _, s := range []*Store{a, b, c} {
		users, err := s.Users(t.Context())
		if err != nil || len(users) != 1 || users[0].Name != "updated" || users[0].LimitedBytes != 42 {
			t.Fatalf("diverged: %+v, %v", users, err)
		}
	}
	replicaExec(t, a, "DELETE FROM users WHERE id='user'")
	replicaExec(t, b, "UPDATE users SET name='offline edit' WHERE id='user'")
	replicate(t, a, b)
	replicate(t, b, a)
	replicate(t, b, c)
	for _, s := range []*Store{a, b, c} {
		users, err := s.Users(t.Context())
		if err != nil || len(users) != 0 {
			t.Fatalf("deleted record resurrected: %+v, %v", users, err)
		}
	}
	replicaUser(t, c, "user", "different")
	replicate(t, c, b)
	replicate(t, b, a)
	users, err := a.Users(t.Context())
	if err != nil || len(users) != 1 || users[0].SubID != "different" {
		t.Fatalf("causal recreation failed: %+v, %v", users, err)
	}
}

func TestReplicationV2ReorderingRestartAndSnapshot(t *testing.T) {
	a := openReplica(t, filepath.Join(t.TempDir(), "a.db"))
	path := filepath.Join(t.TempDir(), "b.db")
	b := openReplica(t, path)
	replicaUser(t, a, "user", "sub")
	for i := 0; i < 280; i++ {
		replicaExec(t, a, "UPDATE users SET name=? WHERE id='user'", fmt.Sprint(i))
	}
	have, _ := b.ReplicationVector(t.Context())
	page, err := a.ReplicationChanges(t.Context(), have)
	if err != nil || len(page.Operations) < 2 {
		t.Fatalf("initial page: %+v %v", page, err)
	}
	late := ReplicationPage{Operations: page.Operations[1:]}
	for range 2 {
		if err = b.ApplyReplication(t.Context(), late); err != nil {
			t.Fatal(err)
		}
	}
	if err = b.DB.Close(); err != nil {
		t.Fatal(err)
	}
	b = openReplica(t, path)
	if err = a.CompactReplication(t.Context()); err != nil {
		t.Fatal(err)
	}
	snapshot, err := a.ReplicationChanges(t.Context(), have)
	if err != nil || snapshot.Snapshot == nil {
		t.Fatalf("expected snapshot: %+v %v", snapshot, err)
	}
	replicate(t, a, b)
	replicate(t, a, b)
	users, err := b.Users(t.Context())
	if err != nil || len(users) != 1 || users[0].Name != "279" {
		t.Fatalf("snapshot state: %+v %v", users, err)
	}
	c := openReplica(t, filepath.Join(t.TempDir(), "c.db"))
	replicate(t, b, c)
	users, err = c.Users(t.Context())
	if err != nil || len(users) != 1 || users[0].Name != "279" {
		t.Fatalf("relayed snapshot state: %+v %v", users, err)
	}
}

func TestReplicationV2UniqueConflictAndUnrelatedWrites(t *testing.T) {
	a := openReplica(t, filepath.Join(t.TempDir(), "a.db"))
	b := openReplica(t, filepath.Join(t.TempDir(), "b.db"))
	replicaUser(t, a, "a", "shared")
	replicaUser(t, b, "b", "shared")
	replicaExec(t, a, "INSERT INTO templates VALUES('sample','Sample','client','{}')")
	replicate(t, a, b)
	replicate(t, b, a)
	for _, s := range []*Store{a, b} {
		users, err := s.Users(t.Context())
		if err != nil || len(users) != 1 || users[0].ID != "b" {
			t.Fatalf("unique winner: %+v %v", users, err)
		}
		templates, err := s.Templates(t.Context())
		if err != nil || len(templates) != 1 {
			t.Fatalf("unrelated write rolled back: %+v %v", templates, err)
		}
	}
	replicaExec(t, b, "DELETE FROM users WHERE id='b'")
	if err := b.ReconcileReplicatedUsers(t.Context()); err != nil {
		t.Fatal(err)
	}
	replicate(t, b, a)
	for _, s := range []*Store{a, b} {
		users, err := s.Users(t.Context())
		if err != nil || len(users) != 1 || users[0].ID != "a" {
			t.Fatalf("claim not released: %+v %v", users, err)
		}
	}
}

func TestReplicationV2RollsBackOperationWithLocalMutation(t *testing.T) {
	s := openReplica(t, filepath.Join(t.TempDir(), "state.db"))
	identity, err := s.Identity()
	if err != nil {
		t.Fatal(err)
	}
	before, err := s.ReplicationVector(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO templates VALUES('lost','Uncommitted','client','{}')"); err != nil {
		t.Fatal(err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	after, err := s.ReplicationVector(t.Context())
	if err != nil || after[identity.ID] != before[identity.ID] {
		t.Fatalf("rollback advanced checkpoint: %v %v", after, err)
	}
	replicaExec(t, s, "INSERT INTO templates VALUES('kept','Committed','client','{}')")
	page, err := s.ReplicationChanges(t.Context(), before)
	if err != nil || len(page.Operations) != 1 || page.Operations[0].Key != "kept" || page.Operations[0].Sequence != before[identity.ID]+1 {
		t.Fatalf("journal lost atomicity: %+v %v", page, err)
	}
}
