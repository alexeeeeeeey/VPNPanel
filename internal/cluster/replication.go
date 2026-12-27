package cluster

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"vpnpanel/internal/buildinfo"
	"vpnpanel/internal/store"
	"vpnpanel/internal/subscription"
	"vpnpanel/internal/update"
)

type packet struct {
	UpdateTo      string `json:",omitempty"`
	Protection    Protection
	Archive       []byte `json:",omitempty"`
	Chain         []appointment
	Prepare       bool
	KnownActivity string
	Data          store.Snapshot
	Quota         json.RawMessage
	Resets        store.Snapshot `json:",omitempty"`
	Settings      *subscription.Settings
	Promote       *appointment
	Peers         []Peer
	History       store.Snapshot
}
type reply struct {
	UpdateTo      string `json:"-"`
	LatestArchive string
	ArchiveReady  bool
	Receipt       []byte
	Digest        string
	ListenerError string
	Metrics       json.RawMessage
	Candidate     ed25519.PublicKey
	Activity      store.Snapshot
}

func digest(data store.Snapshot) string {
	raw, _ := json.Marshal(data)
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}
func shared(ctx context.Context, tx *sql.Tx, all bool) (store.Snapshot, error) {
	tables := store.ClientTables
	if all {
		tables = store.Shared
	}
	return store.ReadSnapshot(ctx, tx, tables, "")
}
func Receive(r *http.Request, s *store.Store, sub *subscription.Service) (reply, error) {
	var out reply
	var in packet
	raw, err := body(r)
	if err == nil && r.Header.Get("Content-Encoding") == "gzip" {
		gz, e := gzip.NewReader(bytes.NewReader(raw))
		if e != nil {
			return out, e
		}
		defer gz.Close()
		raw, err = io.ReadAll(io.LimitReader(gz, expandedLimit+1))
	}
	if err != nil || len(raw) > expandedLimit || json.Unmarshal(raw, &in) != nil {
		return out, errors.New("bad packet")
	}
	ctx := r.Context()
	self, err := s.Identity()
	if err != nil {
		return out, err
	}
	st, err := Load(s.DB)
	if err != nil {
		return out, err
	}
	denied := errors.New("invalid authority")
	if st.Role == "standalone" && (len(st.Trusted) != ed25519.PublicKeySize || len(in.Chain) == 0 || !bytes.Equal(st.Trusted, in.Chain[len(in.Chain)-1].Public)) {
		return out, denied
	}
	if st.Role == "worker" && len(st.Chain) == 0 {
		return out, denied
	}
	reset, err := st.authority(in)
	if err != nil {
		return out, err
	}
	// A lost activation response must not reapply the transfer or overwrite newer edits.
	epoch := len(in.Chain)
	if in.Promote != nil && epoch > 0 && len(st.Chain) > epoch && st.Chain[epoch].ID == self.ID {
		previous := State{Chain: st.Chain[:epoch+1]}
		if !previous.accept(append(in.Chain, *in.Promote)) || !Verify(r, self.ID, in.Chain[epoch-1].Public) {
			return out, denied
		}
		err = s.DB.QueryRow("SELECT signature FROM receipts WHERE epoch=?", epoch).Scan(&out.Receipt)
		return out, err
	}
	if st.Role != "worker" && st.Role != "standalone" || !st.accept(in.Chain) || !Verify(r, self.ID, in.Chain[len(in.Chain)-1].Public) {
		return out, denied
	}
	if !Remember(s.DB, r) {
		return out, denied
	}
	if len(in.Archive) > 0 {
		if st.Role != "worker" || reset || len(st.Protection.Owners) == 0 {
			return out, denied
		}
		tx, e := s.DB.BeginTx(ctx, nil)
		if e != nil {
			return out, e
		}
		defer tx.Rollback()
		dump, e := readDump(in.Archive)
		if e != nil || !bytes.Equal(serial(dump.Protection), serial(st.Protection)) || !bytes.Equal(serial(dump.Chain), serial(in.Chain)) {
			return out, errInvalidRecovery
		}
		if e = retain(tx, in.Archive, time.Now().Unix()); e != nil {
			return out, e
		}
		return out, tx.Commit()
	}
	joining := st.Role == "standalone"
	if joining {
		if in.Promote != nil {
			return out, denied
		}

		st.Trusted = nil
		st.Role = "worker"
	}
	st.Chain = in.Chain
	if in.Prepare {
		_, st.Private, err = ed25519.GenerateKey(nil)
		if err != nil {
			return out, err
		}
	}
	if len(st.Private) == ed25519.PrivateKeySize {
		out.Candidate = st.Private.Public().(ed25519.PublicKey)
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if joining {
		var current string
		if err = tx.QueryRow("SELECT json_extract(state,'$.Trusted') FROM control WHERE role='standalone'").Scan(&current); err != nil || current != st.LeaderPublic() {
			return out, denied
		}
	}
	if reset {
		if err = clearAuthority(tx); err != nil {
			return out, err
		}
		for _, t := range store.Activity {
			if _, err = tx.Exec("DELETE FROM "+t.Name+" WHERE "+t.Owner+"<>?", self.ID); err != nil {
				return out, err
			}
		}
	}
	if len(st.Protection.Owners) > 0 {
		var at int64
		out.LatestArchive, at, err = latest(tx)
		if err != nil {
			return out, err
		}
		out.ArchiveReady = time.Now().Unix()-at >= int64(minimumInterval/time.Second)
	}
	if in.Promote != nil {
		a := *in.Promote
		chain := append(st.Chain, a)
		if !st.accept(chain) || a.ID != self.ID || !bytes.Equal(a.Public, out.Candidate) {
			return out, denied
		}
		out.Receipt = ed25519.Sign(st.Private, append([]byte("activated/"), a.Signature...))
		if _, err = tx.Exec("INSERT INTO receipts VALUES(?,?)", epoch, out.Receipt); err != nil {
			return out, err
		}
		st.Role = "leader"
		st.Chain = chain
		for _, p := range in.Peers {
			if _, err = p.Validate(); err != nil {
				return out, err
			}
			if _, err = tx.Exec("INSERT INTO panel_nodes(id,name,url) VALUES(?,?,?)", p.ID, p.Name, p.URL); err != nil {
				return out, err
			}
		}
		if err = in.History.ImportOthers(ctx, tx, self.ID); err != nil {
			return out, err
		}
		if _, err = tx.Exec("DELETE FROM external_usage"); err != nil {
			return out, err
		}
	} else {
		out.Activity, err = store.ReadSnapshot(ctx, tx, store.Activity, self.ID)
		if err != nil {
			return out, err
		}
		if digest(out.Activity) == in.KnownActivity {
			out.Activity = nil
		}
		if len(in.Quota) > 0 && in.Quota[0] == '[' {
			if _, err = tx.Exec("DELETE FROM external_usage"); err != nil {
				return out, err
			}
			if _, err = tx.Exec(`INSERT INTO external_usage(user_id,period,total,upload)
 SELECT value->>0,value->>1,value->>2,coalesce(value->>3,0) FROM json_each(?)`, string(in.Quota)); err != nil {
				return out, err
			}
		}
	}
	if in.Data != nil {
		tables := store.Shared
		if in.Promote == nil {
			tables = store.ClientTables
		}
		if err = in.Data.Apply(ctx, tx, tables, ""); err != nil {
			return out, err
		}
	}
	// Apply offsets after replacing users, which clears their old offsets.
	if in.Promote == nil && len(in.Quota) > 0 && in.Quota[0] == '[' {
		if err = in.Resets.Apply(ctx, tx, store.QuotaResets, ""); err != nil {
			return out, err
		}
	}
	current, err := shared(ctx, tx, false)
	if err != nil {
		return out, err
	}
	out.Digest = digest(current)
	if err = st.save(tx); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	if in.Promote != nil {
		s.Notify()
	} else if !in.Prepare {
		out.UpdateTo = in.UpdateTo
	}
	if in.Settings != nil && sub != nil {
		local := sub.Status()["settings"].(subscription.Settings)
		next := *in.Settings
		next.PublicURL = local.PublicURL
		if local != next || (next.Enabled && !sub.Status()["running"].(bool)) {
			if e := sub.Apply(ctx, next, true); e != nil {
				out.ListenerError = e.Error()
			}
		}
	}
	return out, err
}

const expandedLimit = 64 << 20

func encodePacket(in packet) ([]byte, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	if len(raw) > expandedLimit {
		return nil, errors.New("снимок превышает 64 МиБ")
	}
	var buf bytes.Buffer
	writer, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if _, err = writer.Write(raw); err != nil {
		return nil, err
	}
	if err = writer.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > Limit {
		return nil, errors.New("сжатый снимок превышает 8 МиБ")
	}
	return buf.Bytes(), nil
}
func send(ctx context.Context, st State, p Peer, in packet) (reply, error) {
	var out reply
	if _, err := p.Validate(); err != nil {
		return out, err
	}
	raw, err := encodePacket(in)
	if err != nil {
		return out, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", p.URL+"/node-api/control", bytes.NewReader(raw))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Content-Encoding", "gzip")
	if err = st.Sign(req, p.ID, "control"); err != nil {
		return out, err
	}
	client := http.Client{Transport: Transport, Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return out, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return out, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	err = json.NewDecoder(io.LimitReader(res.Body, expandedLimit)).Decode(&out)
	return out, err
}
func peers(db *sql.DB) ([]Peer, error) {
	rows, err := db.Query("SELECT id,name,url FROM panel_nodes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []Peer
	for rows.Next() {
		var p Peer
		if err = rows.Scan(&p.ID, &p.Name, &p.URL); err != nil {
			return nil, err
		}
		result = append(result, p)
	}
	return result, rows.Err()
}

const externalUsage = `SELECT user_id,period,sum(limited_up+limited_down) total,sum(limited_up) upload
 FROM xray_usage WHERE node_id<>? AND period=? GROUP BY user_id,period`

func snapshot(ctx context.Context, s *store.Store, st State, p Peer, full bool) (packet, error) {
	in := packet{Chain: st.Chain, Protection: st.Protection}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return in, err
	}
	defer tx.Rollback()
	in.Data, err = shared(ctx, tx, full)
	if err != nil {
		return in, err
	}
	if full {
		in.History, err = store.ReadSnapshot(ctx, tx, store.Activity, "")
		return in, err
	}
	known, err := store.ReadSnapshot(ctx, tx, store.Activity, p.ID)
	if err != nil {
		return in, err
	}
	in.KnownActivity = digest(known)
	var raw string
	err = tx.QueryRow(`SELECT json_group_array(json_array(user_id,period,total,upload)) FROM (`+externalUsage+`)`, p.ID, store.BillingPeriod(time.Now())).Scan(&raw)
	if err != nil {
		return in, err
	}
	in.Quota = json.RawMessage(raw)
	in.Resets, err = store.ReadSnapshot(ctx, tx, store.QuotaResets, "")
	if err != nil {
		return in, err
	}
	var settings []byte
	err = tx.QueryRow("SELECT body FROM subscription_settings").Scan(&settings)
	if errors.Is(err, sql.ErrNoRows) {
		return in, nil
	}
	if err == nil {
		err = json.Unmarshal(settings, &in.Settings)
	}
	return in, err
}
func syncPeer(ctx context.Context, s *store.Store, st State, p Peer, prepare bool) (ed25519.PublicKey, error) {
	in, err := snapshot(ctx, s, st, p, false)
	if err != nil {
		return nil, err
	}
	in.Prepare = prepare
	if !prepare {
		// Only a restarted leader running the approved release can distribute it.
		err = s.DB.QueryRowContext(ctx, "SELECT version FROM node_updates WHERE id=? AND version=?", p.ID, buildinfo.Version).Scan(&in.UpdateTo)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
	}
	data := in.Data
	in.Data = nil
	out, err := send(ctx, st, p, in)
	if err != nil {
		return nil, err
	}
	if out.Digest != digest(data) {
		in.Prepare = false
		in.Data = data
		if out.Activity != nil {
			in.KnownActivity = digest(out.Activity)
		}
		previousActivity := out.Activity
		out, err = send(ctx, st, p, in)
		if err != nil {
			return nil, err
		}
		if out.Activity == nil {
			out.Activity = previousActivity
		}
		if out.Digest != digest(data) {
			return nil, errors.New("snapshot mismatch")
		}
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if out.Activity != nil {
		if err = out.Activity.Apply(ctx, tx, store.Activity, p.ID); err != nil {
			return nil, err
		}
	}
	if len(out.Metrics) > 65536 {
		return nil, errors.New("metrics too large")
	}
	if in.UpdateTo != "" {
		var status struct{ Version string }
		if json.Unmarshal(out.Metrics, &status) == nil && update.Reached(status.Version, in.UpdateTo) {
			if _, err := tx.Exec("DELETE FROM node_updates WHERE id=? AND version=?", p.ID, in.UpdateTo); err != nil {
				return nil, err
			}
		}
	}
	if _, err = tx.Exec("INSERT INTO node_sync VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET checked=excluded.checked,error='',metrics=excluded.metrics", p.ID, time.Now().Unix(), "", string(out.Metrics)); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	if !prepare {
		if err = replicateArchive(ctx, s, st, p, out.LatestArchive, out.ArchiveReady); err != nil {
			return nil, fmt.Errorf("архив: %w", err)
		}
	}
	if out.ListenerError != "" {
		return nil, fmt.Errorf("подписки: %.256s", out.ListenerError)
	}
	return out.Candidate, nil
}

// Transfer runs under the exclusive control lock. Persist the decision before
// contacting the successor so a restart can never restore two writable panels.
func Transfer(ctx context.Context, s *store.Store, id, basePath string) error {
	st, err := Load(s.DB)
	if err != nil {
		return err
	}
	if st.Role != "leader" {
		return errors.New("передача доступна только головному узлу")
	}
	self, err := s.Identity()
	if err != nil {
		return err
	}
	old := Peer{self.ID, self.Name, self.URL}
	if u, err := old.Validate(); err != nil || u.Path != basePath {
		return errors.New("укажите URL текущего узла с его базовым путём")
	}
	nodes, err := peers(s.DB)
	if err != nil {
		return err
	}
	for _, p := range nodes {
		if p.ID != id {
			continue
		}
		pub, err := syncPeer(ctx, s, st, p, true)
		if err != nil {
			return err
		}
		if len(pub) != ed25519.PublicKeySize {
			return errors.New("invalid candidate")
		}
		a := appointment{ID: id, Public: pub}
		a.Signature = ed25519.Sign(st.Private, a.message(len(st.Chain)))
		st.Pending = &p
		st.Next = &a
		st.Role = "transferring"
		in, err := handoff(ctx, s, st)
		if err != nil {
			return err
		}
		if _, err = encodePacket(in); err != nil {
			return err
		}
		raw, err := json.Marshal(in)
		if err != nil {
			return err
		}
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err = tx.Exec("INSERT INTO handoff VALUES(1,?)", raw); err != nil {
			return err
		}
		if err = st.save(tx); err != nil {
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		s.Notify()
		return nil
	}
	return errors.New("сервер не найден")
}
func handoff(ctx context.Context, s *store.Store, st State) (packet, error) {
	in, err := snapshot(ctx, s, st, *st.Pending, true)
	if err != nil {
		return in, err
	}
	in.Promote = st.Next
	nodes, err := peers(s.DB)
	if err != nil {
		return in, err
	}
	for _, p := range nodes {
		if p.ID != st.Pending.ID {
			in.Peers = append(in.Peers, p)
		}
	}
	self, err := s.Identity()
	if err != nil {
		return in, err
	}
	in.Peers = append(in.Peers, Peer{self.ID, self.Name, self.URL})
	return in, nil
}
func complete(ctx context.Context, s *store.Store, st State) error {
	var raw []byte
	var in packet
	err := s.DB.QueryRowContext(ctx, "SELECT body FROM handoff").Scan(&raw)
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &in); err != nil {
		return err
	}
	out, err := send(ctx, st, *st.Pending, in)
	if err != nil {
		return err
	}
	if !ed25519.Verify(st.Next.Public, append([]byte("activated/"), st.Next.Signature...), out.Receipt) {
		return errors.New("missing activation receipt")
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("DELETE FROM archive_source; DELETE FROM handoff; DELETE FROM panel_nodes; DELETE FROM templates WHERE kind='server' AND id NOT IN (SELECT template_id FROM node_config)"); err != nil {
		return err
	}
	// Preserve the last known quota until the new leader can reach us.
	if _, err = tx.Exec("DELETE FROM external_usage"); err != nil {
		return err
	}
	var self string
	if err = tx.QueryRow("SELECT uuid FROM node_identity").Scan(&self); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO external_usage(user_id,period,total,upload) "+externalUsage, self, store.BillingPeriod(time.Now())); err != nil {
		return err
	}
	for _, t := range store.Activity {
		if _, err = tx.Exec("DELETE FROM "+t.Name+" WHERE "+t.Owner+"<>?", self); err != nil {
			return err
		}
	}
	next := State{Role: "worker", Protection: st.Protection, Chain: append(st.Chain, *st.Next)}
	if err = next.save(tx); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Remove pages containing the former signing key from the WAL after demotion.
	if _, err = s.DB.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		log.Printf("checkpoint: %v", err)
	}
	return nil
}

// Each node has a single sender. Coalesce bursts while a request is in flight.
func Run(ctx context.Context, s *store.Store) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	var nextCleanup time.Time
	queues := map[Peer]chan struct{}{}
	var workers sync.WaitGroup
	defer func() {
		for _, q := range queues {
			close(q)
		}
		workers.Wait()
	}()
	s.Notify()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.Wake:
		}
		now := time.Now()
		if !now.Before(nextCleanup) {
			if err := s.PruneActivity(ctx, now); err != nil {
				log.Printf("activity cleanup: %v", err)
			}
			nextCleanup = now.Add(time.Hour)
		}
		if err := s.PublishTraffic(ctx, now); err != nil {
			log.Printf("traffic: %v", err)
		}
		st, err := Load(s.DB)
		if err != nil {
			log.Printf("role: %v", err)
			continue
		}
		if st.Role == "transferring" {
			s.Control.Lock()
			st, err = Load(s.DB)
			if err == nil && st.Role == "transferring" {
				err = complete(ctx, s, st)
			}
			s.Control.Unlock()
			if err != nil {
				log.Printf("handoff: %v", err)
				continue
			}
			st.Role = "worker"
		}
		current := map[Peer]bool{}
		if st.Role == "leader" {
			s.Control.RLock()
			fresh, loadErr := Load(s.DB)
			if loadErr == nil {
				loadErr = createArchive(ctx, s, fresh, time.Now().Unix())
			}
			if loadErr != nil {
				log.Printf("archive: %v", loadErr)
				_, _ = s.DB.ExecContext(ctx, "INSERT OR REPLACE INTO archive_status VALUES(1,?)", loadErr.Error())
			} else {
				_, _ = s.DB.ExecContext(ctx, "DELETE FROM archive_status")
			}
			s.Control.RUnlock()
			nodes, err := peers(s.DB)
			if err != nil {
				log.Printf("inventory: %v", err)
				continue
			}
			for _, p := range nodes {
				current[p] = true
				q := queues[p]
				if q == nil {
					q = make(chan struct{}, 1)
					queues[p] = q
					workers.Go(func() {
						for range q {
							poll(ctx, s, p)
						}
					})
				}
				select {
				case q <- struct{}{}:
				default:
				}
			}
		}
		for p, q := range queues {
			if !current[p] {
				close(q)
				delete(queues, p)
			}
		}
	}
}
func poll(ctx context.Context, s *store.Store, p Peer) {
	s.Control.RLock()
	defer s.Control.RUnlock()
	st, err := Load(s.DB)
	if err != nil || st.Role != "leader" {
		return
	}
	var exists bool
	if err = s.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM panel_nodes WHERE id=? AND url=?)", p.ID, p.URL).Scan(&exists); err != nil || !exists {
		return
	}
	if _, err = syncPeer(ctx, s, st, p, false); err != nil {
		log.Printf("sync %s: %v", p.ID, err)
		_, _ = s.DB.ExecContext(ctx, "INSERT INTO node_sync VALUES(?,?,?,'null') ON CONFLICT(id) DO UPDATE SET checked=excluded.checked,error=excluded.error", p.ID, time.Now().Unix(), err.Error())
	}
}
