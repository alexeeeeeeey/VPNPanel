package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	_ "modernc.org/sqlite"
	"os"
	"sort"
	"sync"

	"vpnpanel/internal/config"
)

type Store struct {
	DB      *sql.DB
	Control sync.RWMutex
	Wake    chan struct{}
}
type Identity struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

func (s *Store) Identity() (Identity, error) {
	return s.identity(context.Background())
}

func (s *Store) identity(ctx context.Context) (Identity, error) {
	var result Identity
	err := s.DB.QueryRowContext(ctx, "SELECT uuid,name,url FROM node_identity WHERE singleton=1").Scan(&result.ID, &result.Name, &result.URL)
	return result, err
}

type Template struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	Body string `json:"body"`
}

func UUID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var legacy bool
	if err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE name='replication_guard')").Scan(&legacy); err != nil || legacy {
		db.Close()
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("legacy replication database: initialize a fresh panel database")
	}
	var controlExists bool
	if err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='control')").Scan(&controlExists); err != nil {
		db.Close()
		return nil, err
	}
	if controlExists {
		var incompatible bool
		err = db.QueryRow(`SELECT EXISTS(SELECT 1 FROM control
 WHERE json_array_length(CAST(state AS TEXT),'$.Protection.Owners')>0
 AND json_extract(CAST(state AS TEXT),'$.Protection.Owners[0].signing_key') IS NULL)`).Scan(&incompatible)
		if err != nil || incompatible {
			db.Close()
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("база с прежним форматом ключа восстановления не поддерживается")
		}
	}
	_, err = db.Exec(`PRAGMA busy_timeout=5000;
PRAGMA journal_mode=WAL;
PRAGMA secure_delete=ON;
CREATE TABLE IF NOT EXISTS node_identity(singleton INTEGER PRIMARY KEY CHECK(singleton=1),uuid TEXT NOT NULL UNIQUE,name TEXT NOT NULL,url TEXT NOT NULL DEFAULT '');
CREATE TABLE IF NOT EXISTS users (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, uuid TEXT NOT NULL UNIQUE,
 limited_uuid TEXT NOT NULL UNIQUE, enabled INTEGER NOT NULL DEFAULT 1,
 sub_id TEXT NOT NULL UNIQUE, expires_at INTEGER NOT NULL DEFAULT 0,
 created_at INTEGER NOT NULL DEFAULT 0, limited_bytes INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS templates (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, kind TEXT NOT NULL CHECK(kind IN ('client','server')), body TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS xray_control (
 id INTEGER PRIMARY KEY CHECK(id=1), enabled INTEGER NOT NULL DEFAULT 1
);
INSERT OR IGNORE INTO xray_control(id) VALUES(1);
CREATE TABLE IF NOT EXISTS provider_quota (
 id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS subscription_settings (
 id INTEGER PRIMARY KEY CHECK(id=1), body TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS panel_nodes (
 id TEXT PRIMARY KEY, url TEXT NOT NULL, name TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS node_config (
 id INTEGER PRIMARY KEY CHECK(id=1), template_id TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS template_order (
 kind TEXT PRIMARY KEY CHECK(kind IN ('client','server')), body TEXT NOT NULL
);
`)
	if err != nil {
		db.Close()
		return nil, err
	}
	var hasSecret bool
	if err = db.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('panel_nodes') WHERE name='api_key')").Scan(&hasSecret); err == nil && hasSecret {
		_, err = db.Exec(`BEGIN IMMEDIATE;
 CREATE TABLE public_nodes(id TEXT PRIMARY KEY,url TEXT NOT NULL,name TEXT NOT NULL);
 INSERT INTO public_nodes SELECT id,url,name FROM panel_nodes;
 DROP TABLE panel_nodes;
 ALTER TABLE public_nodes RENAME TO panel_nodes;
 COMMIT;`)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	hostname, _ := os.Hostname()
	if _, err := db.Exec("INSERT OR IGNORE INTO node_identity(singleton,uuid,name) VALUES(1,?,?)", UUID(), hostname); err != nil {
		db.Close()
		return nil, err
	}
	result := &Store{DB: db, Wake: make(chan struct{}, 1)}
	if err := result.initActivity(); err != nil {
		db.Close()
		return nil, err
	}
	if err := result.initControl(); err != nil {
		db.Close()
		return nil, err
	}
	return result, nil
}

func (s *Store) Users(ctx context.Context) ([]config.User, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id,name,uuid,limited_uuid,enabled,sub_id,expires_at,created_at,limited_bytes FROM users ORDER BY name,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []config.User{}
	for rows.Next() {
		var u config.User
		if err := rows.Scan(&u.ID, &u.Name, &u.UUID, &u.LimitedUUID, &u.Enabled, &u.SubID, &u.ExpiresAt, &u.CreatedAt, &u.LimitedBytes); err != nil {
			return nil, err
		}
		users = append(users, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	summaries, err := s.ActivitySummaries(ctx)
	if err != nil {
		return nil, err
	}
	for index := range users {
		value := summaries[users[index].ID]
		users[index].TotalMain = value.TotalMain
		users[index].TotalLimited = value.TotalLimited
		users[index].QuotaLimited = value.QuotaLimited
		users[index].LastSeenAt = value.LastSeenAt
		users[index].SubscriptionLastSeenAt = value.SubscriptionLastSeenAt
		users[index].DeviceCount = value.DeviceCount
		users[index].UnknownClientCount = value.UnknownClientCount
		if value.TrafficKnown {
			quota := value.QuotaLimited
			users[index].LimitedUsedBytes = &quota
		}
	}
	return users, nil
}

func (s *Store) Templates(ctx context.Context) ([]Template, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id,name,kind,body FROM templates ORDER BY name,id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Template{}
	for rows.Next() {
		var t Template
		if err := rows.Scan(&t.ID, &t.Name, &t.Kind, &t.Body); err != nil {
			return nil, err
		}
		items = append(items, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	var raw string
	order := map[string]int{}
	orderRows, err := s.DB.QueryContext(ctx, "SELECT body FROM template_order")
	if err != nil {
		return nil, err
	}
	defer orderRows.Close()
	for orderRows.Next() {
		if err := orderRows.Scan(&raw); err != nil {
			return nil, err
		}
		var ids []string
		if err := json.Unmarshal([]byte(raw), &ids); err != nil {
			return nil, err
		}
		for index, id := range ids {
			order[id] = index + 1
		}
	}
	if err := orderRows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(items, func(i, j int) bool {
		left, right := order[items[i].ID], order[items[j].ID]
		if left == 0 {
			left = int(^uint(0) >> 1)
		}
		if right == 0 {
			right = int(^uint(0) >> 1)
		}
		return left < right
	})
	return items, nil
}
