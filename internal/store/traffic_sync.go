package store

import (
	"context"
	"database/sql"
	"fmt"
)

const trafficPageLimit = 1024

type TrafficPage struct {
	Node  string          `json:"node"`
	After int64           `json:"after"`
	Rows  []TrafficBucket `json:"rows"`
}

type TrafficBucket struct {
	Seq   int64    `json:"seq"`
	Step  int64    `json:"step"`
	Start int64    `json:"start"`
	User  string   `json:"user"`
	Bytes [4]int64 `json:"bytes"`
}

// Missing revisions are superseded buckets or expired history. Read in
// revision order so that advancing the cursor never skips a live bucket.
func trafficChanges(ctx context.Context, tx *sql.Tx, have VersionVector, page *ReplicationPage) error {
	rows, err := tx.QueryContext(ctx, "SELECT node,seq FROM traffic_progress ORDER BY node")
	if err != nil {
		return err
	}
	var sources []string
	for rows.Next() {
		var node string
		var seq int64
		if err = rows.Scan(&node, &seq); err != nil {
			rows.Close()
			return err
		}
		if have["traffic/"+node] < seq {
			sources = append(sources, node)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	remaining := trafficPageLimit
	for i, node := range sources {
		if remaining == 0 {
			page.More = true
			break
		}
		limit := max(1, remaining/(len(sources)-i))
		after := have["traffic/"+node]
		rows, err := tx.QueryContext(ctx, `SELECT seq,step,bucket,user_id,main_up,main_down,limited_up,limited_down
 FROM traffic_history WHERE node=? AND seq>? ORDER BY seq LIMIT ?`, node, after, limit+1)
		if err != nil {
			return err
		}
		part := TrafficPage{Node: node, After: after}
		for rows.Next() {
			if len(part.Rows) == limit {
				rows.Close()
				page.More = true
				break
			}
			var b TrafficBucket
			if err = rows.Scan(&b.Seq, &b.Step, &b.Start, &b.User, &b.Bytes[0], &b.Bytes[1], &b.Bytes[2], &b.Bytes[3]); err != nil {
				rows.Close()
				return err
			}
			part.Rows = append(part.Rows, b)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		if len(part.Rows) > 0 {
			page.Traffic = append(page.Traffic, part)
			remaining -= len(part.Rows)
		}
	}
	return nil
}

func applyTraffic(ctx context.Context, tx *sql.Tx, local string, page *TrafficPage) error {
	if len(page.Node) != 36 || page.After < 0 || len(page.Rows) == 0 || len(page.Rows) > trafficPageLimit {
		return fmt.Errorf("invalid traffic page")
	}
	var current int64
	if err := tx.QueryRowContext(ctx, "SELECT COALESCE((SELECT seq FROM traffic_progress WHERE node=?),0)", page.Node).Scan(&current); err != nil {
		return err
	}
	if page.After > current {
		return ErrSnapshotAhead
	}
	prev := page.After
	for _, b := range page.Rows {
		if b.Seq <= prev || (b.Step != trafficHour && b.Step != trafficDay) || b.Start <= 0 || (b.Start+moscowOffset)%b.Step != 0 || b.User == "" || min(b.Bytes[0], b.Bytes[1], b.Bytes[2], b.Bytes[3]) < 0 {
			return fmt.Errorf("invalid traffic bucket")
		}
		prev = b.Seq
		if b.Seq <= current {
			continue
		}
		if page.Node == local {
			return fmt.Errorf("unexpected local traffic revision")
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO traffic_history VALUES(?,?,?,?,?,?,?,?,?)
 ON CONFLICT(step,bucket,node,user_id) DO UPDATE SET seq=excluded.seq,
 main_up=excluded.main_up,main_down=excluded.main_down,limited_up=excluded.limited_up,limited_down=excluded.limited_down`,
			page.Node, b.Seq, b.Step, b.Start, b.User, b.Bytes[0], b.Bytes[1], b.Bytes[2], b.Bytes[3])
		if err != nil {
			return err
		}
	}
	if prev <= current {
		return nil
	}
	_, err := tx.ExecContext(ctx, "INSERT INTO traffic_progress VALUES(?,?) ON CONFLICT(node) DO UPDATE SET seq=excluded.seq", page.Node, prev)
	return err
}
