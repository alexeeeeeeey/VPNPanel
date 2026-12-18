package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

const (
	trafficHour  = 3600
	trafficDay   = 24 * trafficHour
	moscowOffset = 3 * trafficHour
)

const trafficSchema = `
CREATE TABLE IF NOT EXISTS traffic_pending (
 hour INTEGER NOT NULL,user_id TEXT NOT NULL,
 main_up INTEGER NOT NULL,main_down INTEGER NOT NULL,limited_up INTEGER NOT NULL,limited_down INTEGER NOT NULL,
 PRIMARY KEY(hour,user_id)) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS traffic_history (
 node TEXT NOT NULL,seq INTEGER NOT NULL,step INTEGER NOT NULL,bucket INTEGER NOT NULL,user_id TEXT NOT NULL,
 main_up INTEGER NOT NULL,main_down INTEGER NOT NULL,limited_up INTEGER NOT NULL,limited_down INTEGER NOT NULL,
 PRIMARY KEY(step,bucket,node,user_id), UNIQUE(node,seq)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS traffic_user ON traffic_history(user_id,step,bucket);
CREATE TABLE IF NOT EXISTS traffic_progress(node TEXT PRIMARY KEY,seq INTEGER NOT NULL);
`

func recordHour(ctx context.Context, tx *sql.Tx, at time.Time, d TrafficDelta) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO traffic_pending VALUES(?,?,?,?,?,?)
 ON CONFLICT(hour,user_id) DO UPDATE SET
 main_up=main_up+excluded.main_up,main_down=main_down+excluded.main_down,
 limited_up=limited_up+excluded.limited_up,limited_down=limited_down+excluded.limited_down`,
		at.Truncate(time.Hour).Unix(), d.UserID, d.MainUp, d.MainDown, d.LimitedUp, d.LimitedDown)
	return err
}

// PublishTraffic moves the local increments into cumulative buckets. Only the
// latest revision of each bucket is needed to catch up a disconnected peer.
func (s *Store) PublishTraffic(ctx context.Context, now time.Time) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `
 WITH increments AS (
 SELECT 3600 AS step,hour AS bucket,user_id,main_up,main_down,limited_up,limited_down FROM traffic_pending
 UNION ALL
 SELECT 86400,(hour+10800)/86400*86400-10800,user_id,
 SUM(main_up),SUM(main_down),SUM(limited_up),SUM(limited_down) FROM traffic_pending GROUP BY 2,3
 ), source AS (
 SELECT uuid,COALESCE((SELECT seq FROM traffic_progress WHERE node=uuid),0) AS last_seq FROM node_identity
 )
 INSERT INTO traffic_history
 SELECT uuid,last_seq+row_number() OVER (ORDER BY step,bucket,user_id),step,bucket,user_id,
 main_up,main_down,limited_up,limited_down FROM increments,source WHERE true
 ON CONFLICT(step,bucket,node,user_id) DO UPDATE SET seq=excluded.seq,
 main_up=main_up+excluded.main_up,main_down=main_down+excluded.main_down,
 limited_up=limited_up+excluded.limited_up,limited_down=limited_down+excluded.limited_down;
 INSERT INTO traffic_progress
 SELECT node,seq FROM traffic_history WHERE node=(SELECT uuid FROM node_identity)
 ORDER BY seq DESC LIMIT 1
 ON CONFLICT(node) DO UPDATE SET seq=excluded.seq WHERE traffic_progress.seq<excluded.seq;
 DELETE FROM traffic_pending;`)
	if err != nil {
		return err
	}
	for _, period := range []string{"31d", "365d"} {
		start, step, _ := trafficWindow(now, period)
		if _, err = tx.ExecContext(ctx, "DELETE FROM traffic_history WHERE step=? AND bucket<?", step, start); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type TrafficSeries struct {
	Start  int64      `json:"start"`
	Step   int64      `json:"step"`
	Points [][4]int64 `json:"points"`
	Nodes  []string   `json:"nodes"`
}

func trafficWindow(now time.Time, period string) (int64, int64, int) {
	step := int64(trafficHour)
	count := 0
	end := now.Truncate(time.Hour).Unix()
	switch period {
	case "24h":
		count = 24
	case "7d":
		count = 7 * 24
	case "30d":
		count = 30 * 24
	case "31d":
		count = 31 * 24
	case "365d":
		count = 365
		step = trafficDay
		end = (end+moscowOffset)/step*step - moscowOffset
	}
	return end - int64(count-1)*step, step, count
}

func (s *Store) Traffic(ctx context.Context, now time.Time, period, node, user string) (TrafficSeries, error) {
	start, step, count := trafficWindow(now, period)
	if count == 0 {
		return TrafficSeries{}, fmt.Errorf("unknown traffic period %q", period)
	}
	result := TrafficSeries{Start: start, Step: step, Points: make([][4]int64, count), Nodes: []string{}}
	rows, err := s.DB.QueryContext(ctx, "SELECT node FROM traffic_progress UNION SELECT uuid FROM node_identity ORDER BY 1")
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		result.Nodes = append(result.Nodes, id)
	}
	if err = rows.Err(); err != nil {
		return result, err
	}
	// Read both tables in one snapshot so a concurrent publication cannot
	// duplicate or drop a pending increment.
	where := ""
	if user != "" {
		where = " AND user_id=?5"
	}
	query := `SELECT bucket,SUM(main_up),SUM(main_down),SUM(limited_up),SUM(limited_down)
 FROM traffic_history WHERE step=?1 AND bucket>=?2 AND bucket<?3 AND (?4='' OR node=?4)` + where + `
 GROUP BY bucket UNION ALL
 SELECT (hour+10800)/?1*?1-10800 AS bucket,SUM(main_up),SUM(main_down),SUM(limited_up),SUM(limited_down)
 FROM traffic_pending WHERE hour>=?2 AND hour<?3 AND (?4='' OR ?4=(SELECT uuid FROM node_identity))` + where + ` GROUP BY 1`
	args := []any{step, start, start + step*int64(count), node}
	if user != "" {
		args = append(args, user)
	}
	rows, err = s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var bucket int64
		var v [4]int64
		if err = rows.Scan(&bucket, &v[0], &v[1], &v[2], &v[3]); err != nil {
			return result, err
		}
		point := &result.Points[(bucket-start)/step]
		for i, n := range v {
			point[i] += n
		}
	}
	return result, rows.Err()
}
