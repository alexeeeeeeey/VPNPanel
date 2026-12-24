package store

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestUpgradePreservesPeersWithoutBearer(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE panel_nodes(id TEXT PRIMARY KEY,url TEXT NOT NULL,api_key TEXT NOT NULL UNIQUE CHECK(length(api_key)>=32),name TEXT NOT NULL);
 INSERT INTO panel_nodes VALUES('first','https://node.example',hex(randomblob(32)),'First');`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	var name, address string
	if err = s.DB.QueryRow("SELECT name,url FROM panel_nodes WHERE id='first'").Scan(&name, &address); err != nil || name != "First" || address != "https://node.example" {
		t.Fatalf("lost connection: %q %q %v", name, address, err)
	}
	if _, err = s.DB.Exec("INSERT INTO panel_nodes(id,url,name) VALUES('second','https://second.example','Second')"); err != nil {
		t.Fatal(err)
	}
}

func TestOldRecoveryRegistrationStopsUpgradeBeforeChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE control(state BLOB NOT NULL);
 INSERT INTO control VALUES('{"Protection":{"Owners":[{"Encrypt":"old","Verify":"old"}]}}');`); err != nil {
		t.Fatal(err)
	}
	if s, err := Open(path); err == nil {
		s.DB.Close()
		t.Fatal("opened incompatible recovery database")
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type='table'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("database changed: %d %v", count, err)
	}
}
