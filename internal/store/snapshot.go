package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (s *Store) initControl() error {
	_, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS control(id INTEGER PRIMARY KEY CHECK(id=1), role TEXT NOT NULL, state BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS archives(id TEXT PRIMARY KEY,received INTEGER UNIQUE NOT NULL,days INTEGER NOT NULL,expires INTEGER NOT NULL,pinned INTEGER NOT NULL DEFAULT 0,body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS archive_status(id INTEGER PRIMARY KEY CHECK(id=1),issue TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS archive_schedule(days INTEGER PRIMARY KEY,last INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS archive_source(id INTEGER PRIMARY KEY CHECK(id=1),checked INTEGER NOT NULL,digest TEXT NOT NULL,archive TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS recovery_target(id INTEGER PRIMARY KEY CHECK(id=1),secret BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS external_usage(user_id TEXT PRIMARY KEY,period TEXT,total INTEGER,upload INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS node_sync(id TEXT PRIMARY KEY,checked INTEGER,error TEXT,metrics TEXT);
 CREATE TABLE IF NOT EXISTS receipts(epoch INTEGER PRIMARY KEY,signature BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS handoff(id INTEGER PRIMARY KEY CHECK(id=1),body BLOB NOT NULL);
 CREATE TABLE IF NOT EXISTS accepted_commands(signature TEXT PRIMARY KEY,expires INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS node_updates(id TEXT NOT NULL, version TEXT NOT NULL, PRIMARY KEY(id,version));
 CREATE TRIGGER IF NOT EXISTS forget_update AFTER DELETE ON panel_nodes BEGIN DELETE FROM node_updates WHERE id=OLD.id; END;
 CREATE TRIGGER IF NOT EXISTS forget_sync AFTER DELETE ON panel_nodes BEGIN DELETE FROM node_sync WHERE id=OLD.id; END;
 INSERT OR IGNORE INTO control VALUES(1,'standalone','{}');`)
	if err != nil {
		return err
	}
	var hasUpload bool
	err = s.DB.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('external_usage') WHERE name='upload')").Scan(&hasUpload)
	if err == nil && !hasUpload {
		_, err = s.DB.Exec("ALTER TABLE external_usage ADD COLUMN upload INTEGER NOT NULL DEFAULT 0")
	}
	return err
}
func (s *Store) Notify() {
	select {
	case s.Wake <- struct{}{}:
	default:
	}
}

// Only locally defined column lists are used to construct SQL.
type Table struct{ Name, Columns, Owner string }

var limitedResets = Table{"limited_resets", "user_id,period,upload,download", ""}

var QuotaResets = []Table{limitedResets}

var Shared = []Table{
	{"users", "id,name,uuid,limited_uuid,enabled,sub_id,expires_at,created_at,limited_bytes", ""},
	{"templates", "id,name,kind,body", ""},
	{"template_order", "kind,body", ""},
	limitedResets,
}
var ClientTables = []Table{Shared[0], {"templates", "id,name,kind,body", "client"}, {"template_order", "kind,body", "client"}}
var Activity = []Table{
	{"xray_usage", "id,node_id,user_id,period,main_up,main_down,limited_up,limited_down,last_seen_at,sampled_at", "node_id"},
	{"xray_ips", "id,node_id,user_id,credential,ip,last_seen_at", "node_id"},
	{"subscription_devices", "id,node_id,user_id,hwid,user_agent,device_os,os_version,model,app_version,locale,ip,first_seen_at,last_seen_at,request_count", "node_id"},
	{"traffic_history", "node,seq,step,bucket,user_id,main_up,main_down,limited_up,limited_down", "node"},
}

type Snapshot map[string]json.RawMessage

func ReadSnapshot(ctx context.Context, tx *sql.Tx, tables []Table, owner string) (Snapshot, error) {
	data := Snapshot{}
	for _, t := range tables {
		where := ""
		var args []any
		if owner != "" {
			where = " WHERE " + t.Owner + "=?"
			args = append(args, owner)
		}
		if t.Owner == "client" {
			where = " WHERE kind='client'"
		}
		var raw string
		err := tx.QueryRowContext(ctx, "SELECT json_group_array(json_array("+t.Columns+")) FROM "+t.Name+where, args...).Scan(&raw)
		if err != nil {
			return nil, err
		}
		data[t.Name] = json.RawMessage(raw)
	}
	return data, nil
}
func (data Snapshot) Apply(ctx context.Context, tx *sql.Tx, tables []Table, owner string) error {
	for _, t := range tables {
		raw := data[t.Name]
		if t == limitedResets && raw == nil {
			raw = json.RawMessage("[]")
		}
		if len(raw) == 0 || raw[0] != '[' {
			return errors.New("missing snapshot table " + t.Name)
		}
		where := ""
		var args []any
		if owner != "" {
			where = " WHERE " + t.Owner + "=?"
			args = append(args, owner)
			if err := t.validateActivity(raw, owner); err != nil {
				return err
			}
		}
		if t.Owner == "client" {
			where = " WHERE kind='client'"
		}
		if t.Name == "templates" && t.Owner == "" {
			// Keep the successor's local assignment when installing the shared library.
			where = " WHERE kind='client' OR id NOT IN (SELECT template_id FROM node_config)"
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+t.Name+where, args...); err != nil {
			return err
		}
		var values []string
		for i := range strings.Split(t.Columns, ",") {
			values = append(values, fmt.Sprintf("json_extract(value,'$[%d]')", i))
		}
		suffix := ""
		if t.Name == "templates" && t.Owner == "" {
			suffix = " WHERE true ON CONFLICT(id) DO NOTHING"
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO "+t.Name+"("+t.Columns+") SELECT "+strings.Join(values, ",")+" FROM json_each(?)"+suffix, string(raw)); err != nil {
			return err
		}
	}
	return nil
}

// Keep local samples collected after the last poll of the successor.
func (data Snapshot) ImportOthers(ctx context.Context, tx *sql.Tx, self string) error {
	local, err := ReadSnapshot(ctx, tx, Activity, self)
	if err != nil {
		return err
	}
	for _, t := range Activity {
		var rows, own []json.RawMessage
		if json.Unmarshal(data[t.Name], &rows) != nil || json.Unmarshal(local[t.Name], &own) != nil {
			return errors.New("bad history")
		}
		for _, row := range rows {
			var fields []json.RawMessage
			if json.Unmarshal(row, &fields) != nil || len(fields) < 2 {
				return errors.New("bad activity row")
			}
			i := 0
			if t.Owner == "node_id" {
				i = 1
			}
			var id string
			if json.Unmarshal(fields[i], &id) != nil {
				return errors.New("bad activity owner")
			}
			if id != self {
				own = append(own, row)
			}
		}
		if own == nil {
			own = []json.RawMessage{}
		}
		data[t.Name], err = json.Marshal(own)
		if err != nil {
			return err
		}
	}
	return data.Apply(ctx, tx, Activity, "")
}

// A sender must not reserve another node's record IDs, even when those
// records haven't been created yet. Check types before SQLite coercion.
func (t Table) validateActivity(raw json.RawMessage, owner string) error {
	invalid := errors.New("invalid activity from " + owner)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if token, err := dec.Token(); err != nil || token != json.Delim('[') {
		return invalid
	}
	columns := strings.Split(t.Columns, ",")
	for dec.More() {
		var row []any
		if dec.Decode(&row) != nil || len(row) != len(columns) {
			return invalid
		}
		for i, key := range columns {
			switch key {
			case "id", "node_id", "node", "user_id", "period", "credential", "ip", "hwid", "user_agent", "device_os", "os_version", "model", "app_version", "locale":
				value, ok := row[i].(string)
				if !ok || len(value) > 8192 {
					return invalid
				}
			default:
				value, ok := row[i].(json.Number)
				if !ok {
					return invalid
				}
				n, err := value.Int64()
				if err != nil || n < 0 {
					return invalid
				}
				if (strings.HasPrefix(key, "main_") || strings.HasPrefix(key, "limited_")) && n > 1<<55 {
					return invalid
				}
			}
		}
		if t.Name == "traffic_history" {
			if row[0] != owner {
				return invalid
			}
			continue
		}
		if row[1] != owner {
			return invalid
		}
		user := row[2].(string)
		key := row[3].(string)
		var id string
		switch t.Name {
		case "xray_usage":
			if _, err := time.Parse("2006-01", key); err != nil {
				return invalid
			}
			id = activityID(owner, user, key)
		case "xray_ips":
			id = activityID(owner, user, key, row[4].(string))
		case "subscription_devices":
			if key == "" {
				key = "no-hwid:" + row[4].(string)
			}
			id = activityID(owner, user, key)
		}
		if row[0] != id {
			return invalid
		}
	}
	return nil
}
