package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

type VersionVector map[string]int64

type Operation struct {
	Change
	Sequence int64         `json:"seq"`
	Seen     VersionVector `json:"seen,omitempty"`
}

type ReplicationPage struct {
	Traffic    []TrafficPage  `json:"traffic,omitempty"`
	Operations []Operation    `json:"operations,omitempty"`
	More       bool           `json:"more,omitempty"`
	Snapshot   *SnapshotRange `json:"snapshot,omitempty"`
}

type SnapshotRange struct {
	Origin  string `json:"origin"`
	After   int64  `json:"after"`
	Through int64  `json:"through"`
}

const replicationPageBytes = 1 << 20
const ReplicationWireLimit = 8 << 20

type ReplicationRequest struct {
	Have   VersionVector       `json:"have"`
	Page   ReplicationPage     `json:"page"`
	Sender *ReplicationContact `json:"sender,omitempty"`
}

type ReplicationContact struct {
	Identity
	Key string `json:"key"`
}

// Each SQL mutation and its operation commit together, including writes made by
// the collector and the existing HTTP handlers.
func (s *Store) initOperationLog() error {
	identity, err := s.Identity()
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`
CREATE TABLE IF NOT EXISTS replica_progress(origin TEXT PRIMARY KEY,seq INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS replica_floor(origin TEXT PRIMARY KEY,seq INTEGER NOT NULL);
CREATE TABLE IF NOT EXISTS replica_clock(id INTEGER PRIMARY KEY,clock INTEGER NOT NULL);
INSERT OR IGNORE INTO replica_clock VALUES(1,0);
CREATE TABLE IF NOT EXISTS replica_user_projection(id INTEGER PRIMARY KEY,dirty INTEGER NOT NULL);
INSERT OR IGNORE INTO replica_user_projection VALUES(1,0);
CREATE TABLE IF NOT EXISTS replica_ops(
 origin TEXT NOT NULL, seq INTEGER NOT NULL, clock INTEGER NOT NULL,
 kind TEXT NOT NULL, owner TEXT NOT NULL, record_key TEXT NOT NULL, body TEXT, seen TEXT NOT NULL,
 PRIMARY KEY(origin,seq));
CREATE INDEX IF NOT EXISTS replica_ops_record ON replica_ops(kind,owner,record_key,clock,origin,seq);
`)
	if err != nil {
		return err
	}
	var initialized bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM replica_progress WHERE origin=?)", identity.ID).Scan(&initialized); err != nil {
		return err
	}
	if !initialized {
		_, err = tx.Exec(`
INSERT INTO replica_ops
SELECT ?, row_number() OVER (ORDER BY kind,owner,record_key), version,kind,owner,record_key,body,'{}'
FROM replication_changes WHERE kind<>'variable_types';
UPDATE replica_clock SET clock=COALESCE((SELECT MAX(clock) FROM replica_ops),0);
INSERT INTO replica_progress VALUES(?,(SELECT COUNT(*) FROM replica_ops WHERE origin=?));`, identity.ID, identity.ID, identity.ID)
		if err != nil {
			return err
		}
	}
	for _, table := range replicatedTables {
		owner := ""
		if table.owned {
			owner = identity.ID
		}
		var columns, changed []string
		for _, col := range table.columns {
			columns = append(columns, fmt.Sprintf("'%s',NEW.%s", col, col))
			changed = append(changed, fmt.Sprintf("SELECT '%s' AS k, NEW.%s AS v WHERE NEW.%s IS NOT OLD.%s", col, col, col, col))
		}
		for _, action := range []string{"INSERT", "UPDATE", "DELETE"} {
			row, body, extra := "NEW", "json_object("+strings.Join(columns, ",")+")", ""
			if action == "DELETE" {
				row, body = "OLD", "NULL"
			}
			if action == "UPDATE" && !activityTable(table.name) {
				body = "(SELECT json_group_object(k,v) FROM (" + strings.Join(changed, " UNION ALL ") + "))"
				extra = " AND " + body + " <> '{}'"
			}
			dirty := ""
			if table.name == "users" {
				dirty = "UPDATE replica_user_projection SET dirty=1 WHERE id=1;"
			}
			stmt := fmt.Sprintf(`CREATE TRIGGER IF NOT EXISTS replica_log_%s_%s AFTER %s ON %s
WHEN (SELECT importing FROM replication_guard WHERE id=1)=0%s BEGIN
 UPDATE replica_clock SET clock=MAX(clock+1,CAST((julianday('now')-2440587.5)*86400000 AS INTEGER)) WHERE id=1;
 INSERT INTO replica_ops VALUES('%s',(SELECT seq+1 FROM replica_progress WHERE origin='%s'),
 (SELECT clock FROM replica_clock WHERE id=1),'%s','%s',CAST(%s.%s AS TEXT),%s,
 (SELECT json_group_object(origin,seq) FROM replica_progress));
 UPDATE replica_progress SET seq=seq+1 WHERE origin='%s';
 %s
END;`, table.name, strings.ToLower(action), action, table.name, extra, identity.ID, identity.ID, table.name, owner, row, table.key, body, identity.ID, dirty)
			if _, err = tx.Exec(stmt); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

func activityTable(table string) bool {
	return table == "xray_usage" || table == "xray_ips" || table == "subscription_devices"
}

func (s *Store) ReplicationVector(ctx context.Context) (VersionVector, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT origin,seq FROM replica_progress WHERE seq>0 UNION ALL SELECT 'traffic/'||node,seq FROM traffic_progress")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	v := VersionVector{}
	for rows.Next() {
		var origin string
		var seq int64
		if err = rows.Scan(&origin, &seq); err != nil {
			return nil, err
		}
		v[origin] = seq
	}
	return v, rows.Err()
}

const operationColumns = "origin,seq,clock,kind,owner,record_key,body,seen"

func scanOperation(rows *sql.Rows) (Operation, error) {
	var op Operation
	var data sql.NullString
	var seen string
	err := rows.Scan(&op.Origin, &op.Sequence, &op.Version, &op.Table, &op.Owner, &op.Key, &data, &seen)
	if err != nil {
		return op, err
	}
	if data.Valid {
		op.Data = json.RawMessage(data.String)
	} else {
		op.Data = json.RawMessage("null")
	}
	return op, json.Unmarshal([]byte(seen), &op.Seen)
}

func (s *Store) ReplicationChanges(ctx context.Context, have VersionVector) (ReplicationPage, error) {
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ReplicationPage{}, err
	}
	defer tx.Rollback()
	page, err := operationPage(ctx, tx, have)
	if err != nil {
		return page, err
	}
	err = trafficChanges(ctx, tx, have, &page)
	return page, err
}

func operationPage(ctx context.Context, tx *sql.Tx, have VersionVector) (ReplicationPage, error) {
	raw, err := json.Marshal(have)
	if err != nil {
		return ReplicationPage{}, err
	}
	var origin string
	var floor int64
	err = tx.QueryRowContext(ctx, `SELECT origin,seq FROM replica_floor WHERE seq>
COALESCE((SELECT value FROM json_each(?) WHERE key=origin),0) ORDER BY origin LIMIT 1`, string(raw)).Scan(&origin, &floor)
	if err == nil {
		return snapshotRange(ctx, tx, origin, have[origin], floor)
	}
	if err != sql.ErrNoRows {
		return ReplicationPage{}, err
	}
	rows, err := tx.QueryContext(ctx, `WITH requested AS (
 SELECT key AS peer_origin,value AS peer_seq FROM json_each(?)
), missing AS MATERIALIZED (
 SELECT origin AS missing_origin,COALESCE(peer_seq,0) AS first,seq AS last
 FROM replica_progress LEFT JOIN requested ON peer_origin=origin WHERE seq>COALESCE(peer_seq,0)
)
SELECT `+operationColumns+` FROM missing CROSS JOIN replica_ops AS op
WHERE op.origin=missing_origin AND op.seq>first AND op.seq<=last
ORDER BY seq-first,origin LIMIT 129`, string(raw))
	if err != nil {
		return ReplicationPage{}, err
	}
	defer rows.Close()
	return readReplicationPage(rows)
}

func readReplicationPage(rows *sql.Rows) (ReplicationPage, error) {
	var page ReplicationPage
	size := 32
	for rows.Next() {
		op, err := scanOperation(rows)
		if err != nil {
			return page, err
		}
		encoded, err := json.Marshal(op)
		if err != nil {
			return page, err
		}
		// The HTTP mutation limit is larger than a normal page. A single such
		// operation may occupy a page of its own.
		if len(page.Operations) > 0 && (size+len(encoded)+1 > replicationPageBytes || len(page.Operations) == 128) {
			page.More = true
			break
		}
		page.Operations = append(page.Operations, op)
		size += len(encoded) + 1
	}
	return page, rows.Err()
}

func snapshotRange(ctx context.Context, tx *sql.Tx, origin string, after, floor int64) (ReplicationPage, error) {
	rows, err := tx.QueryContext(ctx, "SELECT "+operationColumns+" FROM replica_ops WHERE origin=? AND seq>? AND seq<=? ORDER BY seq", origin, after, floor)
	if err != nil {
		return ReplicationPage{}, err
	}
	defer rows.Close()
	page, err := readReplicationPage(rows)
	if err != nil {
		return page, err
	}
	through := floor
	if page.More {
		through = page.Operations[len(page.Operations)-1].Sequence
	}
	page.Snapshot = &SnapshotRange{origin, after, through}
	page.More = true
	return page, nil
}

// Keep a sparse snapshot of each origin's latest contributions. A removed row
// retains one deletion barrier per origin so an offline write cannot resurrect it.
func (s *Store) CompactReplication(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `DELETE FROM replica_ops WHERE rowid IN (SELECT old.rowid FROM replica_ops AS old
WHERE old.seq <= COALESCE((SELECT seq FROM replica_progress WHERE origin=old.origin),0)-128
AND EXISTS(SELECT 1 FROM replica_ops AS newer
 WHERE newer.origin=old.origin AND newer.kind=old.kind AND newer.owner=old.owner AND newer.record_key=old.record_key
 AND newer.seq>old.seq AND newer.seq <= (SELECT seq FROM replica_progress WHERE origin=old.origin)
 AND ((newer.body IS NULL AND (old.body IS NULL OR old.kind NOT IN ('xray_usage','xray_ips','subscription_devices')))
 OR (old.body IS NOT NULL AND newer.body IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM json_each(old.body) AS field WHERE
  json_type(newer.body,'$.'||field.key) IS NULL OR
  (newer.kind IN ('xray_usage','xray_ips','subscription_devices') AND
   CASE field.key
    WHEN 'first_seen_at' THEN json_extract(newer.body,'$.'||field.key)>field.value
    WHEN 'last_seen_at' THEN json_extract(newer.body,'$.'||field.key)<field.value
    WHEN 'sampled_at' THEN json_extract(newer.body,'$.'||field.key)<field.value
    WHEN 'main_up' THEN json_extract(newer.body,'$.'||field.key)<field.value
    WHEN 'main_down' THEN json_extract(newer.body,'$.'||field.key)<field.value
    WHEN 'limited_up' THEN json_extract(newer.body,'$.'||field.key)<field.value
    WHEN 'limited_down' THEN json_extract(newer.body,'$.'||field.key)<field.value
    WHEN 'request_count' THEN json_extract(newer.body,'$.'||field.key)<field.value
    ELSE 0 END)))))
LIMIT 512)
RETURNING origin,seq`)
	if err != nil {
		return err
	}
	floors := VersionVector{}
	for rows.Next() {
		var origin string
		var seq int64
		if err = rows.Scan(&origin, &seq); err != nil {
			rows.Close()
			return err
		}
		floors[origin] = max(floors[origin], seq)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for origin, seq := range floors {
		if _, err = tx.ExecContext(ctx, "INSERT INTO replica_floor VALUES(?,?) ON CONFLICT(origin) DO UPDATE SET seq=MAX(seq,excluded.seq)", origin, seq); err != nil {
			return err
		}
	}
	return tx.Commit()
}
