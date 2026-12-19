package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

var ErrSnapshotAhead = errors.New("snapshot starts after local checkpoint")

type recordID struct{ kind, owner, key string }

func replicationTable(kind string) *replicatedTable {
	for i := range replicatedTables {
		if replicatedTables[i].name == kind {
			return &replicatedTables[i]
		}
	}
	return nil
}

// Checkpoints cover contiguous, durably received prefixes. Out-of-order
// operations stay in SQLite until their preceding operations arrive.
func (s *Store) ApplyReplication(ctx context.Context, page ReplicationPage) error {
	if len(page.Operations) > 128 {
		return fmt.Errorf("replication page has too many operations")
	}
	if len(page.Operations) == 0 && page.Snapshot == nil && len(page.Traffic) == 0 {
		return nil
	}
	identity, err := s.identity(ctx)
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	remaining := trafficPageLimit
	for i := range page.Traffic {
		remaining -= len(page.Traffic[i].Rows)
		if remaining < 0 {
			return fmt.Errorf("traffic page too large")
		}
		if err := applyTraffic(ctx, tx, identity.ID, &page.Traffic[i]); err != nil {
			return err
		}
	}
	affected := map[recordID]struct{}{}
	origins := VersionVector{}
	if snap := page.Snapshot; snap != nil {
		if len(snap.Origin) != 36 || snap.After < 0 || snap.Through <= snap.After {
			return fmt.Errorf("invalid snapshot range")
		}
		var current int64
		if err = tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM replica_progress WHERE origin=?),0)", snap.Origin).Scan(&current); err != nil {
			return err
		}
		if current < snap.After {
			return ErrSnapshotAhead
		}
		if snap.Origin == identity.ID && snap.Through > current {
			return fmt.Errorf("unexpected snapshot from local origin")
		}
		origins[snap.Origin] = current
	}
	for _, op := range page.Operations {
		if err := validateOperation(op); err != nil {
			return err
		}
		if snap := page.Snapshot; snap != nil && (op.Origin != snap.Origin || op.Sequence <= snap.After || op.Sequence > snap.Through) {
			return fmt.Errorf("operation outside snapshot range")
		}
	}
	return applyOperations(ctx, tx, identity.ID, page, affected, origins)
}

func validateOperation(op Operation) error {
	table := replicationTable(op.Table)
	if table == nil || len(op.Origin) != 36 || op.Key == "" || op.Sequence <= 0 || op.Version < 0 {
		return fmt.Errorf("invalid replication operation")
	}
	if (table.owned && len(op.Owner) != 36) || (!table.owned && op.Owner != "") || op.Seen[op.Origin] >= op.Sequence {
		return fmt.Errorf("invalid operation ownership or causal context")
	}
	if string(op.Data) == "null" {
		return nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(op.Data, &fields); err != nil || len(fields) == 0 {
		return fmt.Errorf("invalid replication fields")
	}
	for name, value := range fields {
		if !slices.Contains(table.columns, name) || string(value) == "null" {
			return fmt.Errorf("invalid replicated field %q", name)
		}
		if name != table.key {
			continue
		}
		key := string(value)
		if len(key) > 0 && key[0] == '"' {
			if err := json.Unmarshal(value, &key); err != nil {
				return err
			}
		}
		if key != op.Key {
			return fmt.Errorf("replication key mismatch")
		}
	}
	return nil
}

func applyOperations(ctx context.Context, tx *sql.Tx, local string, page ReplicationPage, affected map[recordID]struct{}, origins VersionVector) error {
	for _, op := range page.Operations {
		seq, ok := origins[op.Origin]
		if !ok {
			if err := tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM replica_progress WHERE origin=?),0)", op.Origin).Scan(&seq); err != nil {
				return err
			}
			origins[op.Origin] = seq
		}
		if op.Sequence <= seq {
			continue
		}
		if op.Origin == local {
			return fmt.Errorf("unexpected operation from local origin")
		}
		seen, err := json.Marshal(op.Seen)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO replica_ops VALUES(?,?,?,?,?,?,?,?)", op.Origin, op.Sequence, op.Version, op.Table, op.Owner, op.Key, nullableBody(op.Data), string(seen)); err != nil {
			return err
		}
	}
	for origin, start := range origins {
		seq := start
		var through int64
		if snap := page.Snapshot; snap != nil {
			through = snap.Through
		}
		rows, err := tx.QueryContext(ctx, "SELECT "+operationColumns+" FROM replica_ops WHERE origin=? AND seq>? ORDER BY seq", origin, start)
		if err != nil {
			return err
		}
		for rows.Next() {
			op, err := scanOperation(rows)
			if err != nil {
				rows.Close()
				return err
			}
			if op.Sequence > max(seq+1, through+1) {
				break
			}
			seq = op.Sequence
			affected[recordID{op.Table, op.Owner, op.Key}] = struct{}{}
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
		if through > start {
			seq = max(seq, through)
			if _, err = tx.ExecContext(ctx, "INSERT INTO replica_floor VALUES(?,?) ON CONFLICT(origin) DO UPDATE SET seq=MAX(seq,excluded.seq)", origin, through); err != nil {
				return err
			}
		}
		if seq == start {
			continue
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO replica_progress VALUES(?,?) ON CONFLICT(origin) DO UPDATE SET seq=excluded.seq;
UPDATE replica_clock SET clock=MAX(clock,COALESCE((SELECT MAX(clock) FROM replica_ops WHERE origin=? AND seq<=?),0)) WHERE id=1`, origin, seq, origin, seq); err != nil {
			return err
		}
	}
	if len(affected) == 0 {
		return tx.Commit()
	}
	if _, err := tx.ExecContext(ctx, "UPDATE replication_guard SET importing=1 WHERE id=1"); err != nil {
		return err
	}
	usersChanged := false
	for id := range affected {
		change, err := mergeRecord(ctx, tx, id)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO replication_changes VALUES(?,?,?,?,?,?)
ON CONFLICT(kind,owner,record_key) DO UPDATE SET version=excluded.version,origin=excluded.origin,body=excluded.body`, id.kind, id.owner, id.key, change.Version, change.Origin, nullableBody(change.Data)); err != nil {
			return err
		}
		if id.kind == "users" {
			usersChanged = true
			continue
		}
		if err = projectRecord(ctx, tx, local, change); err != nil {
			return err
		}
	}
	if usersChanged {
		if err := projectUsers(ctx, tx); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE replication_guard SET importing=0 WHERE id=1"); err != nil {
		return err
	}
	return tx.Commit()
}

func mergeRecord(ctx context.Context, tx *sql.Tx, id recordID) (Change, error) {
	change := Change{Table: id.kind, Owner: id.owner, Key: id.key, Data: json.RawMessage("null")}
	rows, err := tx.QueryContext(ctx, `SELECT `+operationColumns+` FROM replica_ops AS op
WHERE kind=? AND owner=? AND record_key=? AND seq <= (SELECT seq FROM replica_progress WHERE origin=op.origin)
ORDER BY clock,origin,seq`, id.kind, id.owner, id.key)
	if err != nil {
		return change, err
	}
	var operations []Operation
	removes := VersionVector{}
	for rows.Next() {
		op, err := scanOperation(rows)
		if err != nil {
			rows.Close()
			return change, err
		}
		if string(op.Data) == "null" {
			removes[op.Origin] = max(removes[op.Origin], op.Sequence)
		}
		operations = append(operations, op)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return change, err
	}
	if activityTable(id.kind) {
		for _, op := range operations {
			if string(op.Data) == "null" {
				continue
			}
			change, err = mergeActivityState(change, op.Change)
			if err != nil {
				return change, err
			}
		}
		return change, nil
	}
	fields := map[string]json.RawMessage{}
	for _, op := range operations {
		change.Version, change.Origin = op.Version, op.Origin
		if string(op.Data) == "null" || !observes(op.Seen, removes) {
			continue
		}
		var patch map[string]json.RawMessage
		if err := json.Unmarshal(op.Data, &patch); err != nil {
			return change, err
		}
		for key, value := range patch {
			fields[key] = value
		}
	}
	for _, column := range replicationTable(id.kind).columns {
		if _, ok := fields[column]; !ok {
			return change, nil
		}
	}
	change.Data, err = json.Marshal(fields)
	return change, err
}

func observes(have, need VersionVector) bool {
	for origin, seq := range need {
		if have[origin] < seq {
			return false
		}
	}
	return true
}

func projectRecord(ctx context.Context, tx *sql.Tx, local string, change Change) error {
	table := replicationTable(change.Table)
	if change.Table == "node_identity" && change.Owner != local {
		return projectPeerIdentity(ctx, tx, change.Owner)
	}
	if (table.owned && change.Owner != local) || (table.name == "panel_nodes" && change.Key == local) {
		return nil
	}
	if string(change.Data) == "null" {
		if table.name == "node_identity" {
			return nil
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM "+table.name+" WHERE "+table.key+"=?", change.Key)
		return err
	}
	var columns, values, updates []string
	for _, col := range table.columns {
		columns = append(columns, col)
		values = append(values, "json_extract(?1,'$."+col+"')")
		if col != table.key {
			updates = append(updates, col+"=excluded."+col)
		}
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO "+table.name+"("+strings.Join(columns, ",")+") VALUES("+strings.Join(values, ",")+") ON CONFLICT("+table.key+") DO UPDATE SET "+strings.Join(updates, ","), string(change.Data))
	if err == nil && table.name == "panel_nodes" {
		return projectPeerIdentity(ctx, tx, change.Key)
	}
	return err
}

func projectPeerIdentity(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, `
UPDATE panel_nodes SET
 name=COALESCE(json_extract(identity.body,'$.name'),json_extract(peer.body,'$.name')),
 url=COALESCE(NULLIF(json_extract(identity.body,'$.url'),''),json_extract(peer.body,'$.url'))
FROM replication_changes AS peer
LEFT JOIN replication_changes AS identity ON identity.kind='node_identity'
 AND identity.owner=peer.record_key AND identity.record_key=peer.record_key AND identity.body IS NOT NULL
 AND (NULLIF(json_extract(identity.body,'$.url'),'') IS NOT NULL
      OR (identity.version,identity.origin)>(peer.version,peer.origin))
 AND NOT EXISTS (
   SELECT 1 FROM replica_ops AS edit
   WHERE edit.kind='panel_nodes' AND edit.owner='' AND edit.record_key=peer.record_key
     AND edit.seq<=(SELECT seq FROM replica_progress WHERE origin=edit.origin)
     AND edit.body IS NOT NULL AND json_type(edit.body,'$.id') IS NULL
     AND (json_type(edit.body,'$.name') IS NOT NULL OR json_type(edit.body,'$.url') IS NOT NULL)
     AND (edit.clock,edit.origin)>(identity.version,identity.origin)
 )
WHERE panel_nodes.id=? AND peer.kind='panel_nodes' AND peer.owner='' AND peer.record_key=panel_nodes.id
AND peer.body IS NOT NULL`, id)
	return err
}

// Conflicting claims remain in the replicated state. A deterministic greedy
// projection chooses the same winners on every replica and releases old claims
// before any new claim is materialized.
func projectUsers(ctx context.Context, tx *sql.Tx) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM users"); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO users(id,name,uuid,limited_uuid,enabled,sub_id,expires_at,created_at,limited_bytes)
SELECT json_extract(body,'$.id'),json_extract(body,'$.name'),json_extract(body,'$.uuid'),json_extract(body,'$.limited_uuid'),
json_extract(body,'$.enabled'),json_extract(body,'$.sub_id'),json_extract(body,'$.expires_at'),json_extract(body,'$.created_at'),json_extract(body,'$.limited_bytes')
FROM replication_changes WHERE kind='users' AND body IS NOT NULL
ORDER BY record_key DESC`)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE replica_user_projection SET dirty=0 WHERE id=1")
	return err
}

func (s *Store) ReconcileReplicatedUsers(ctx context.Context) error {
	var dirty bool
	if err := s.DB.QueryRowContext(ctx, "SELECT dirty FROM replica_user_projection WHERE id=1").Scan(&dirty); err != nil || !dirty {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var hidden bool
	if err = tx.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM users) <>
 (SELECT COUNT(*) FROM replication_changes WHERE kind='users' AND body IS NOT NULL)`).Scan(&hidden); err != nil {
		return err
	}
	if hidden {
		if _, err = tx.ExecContext(ctx, "UPDATE replication_guard SET importing=1 WHERE id=1"); err != nil {
			return err
		}
		if err = projectUsers(ctx, tx); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE replication_guard SET importing=0 WHERE id=1"); err != nil {
			return err
		}
	} else if _, err = tx.ExecContext(ctx, "UPDATE replica_user_projection SET dirty=0 WHERE id=1"); err != nil {
		return err
	}
	return tx.Commit()
}
