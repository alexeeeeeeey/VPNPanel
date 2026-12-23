package cluster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"vpnpanel/internal/store"
	"vpnpanel/internal/subscription"
)

const archiveLimit = 4 << 20
const day = 86400
const minimumInterval = 6 * time.Hour

func Interval() time.Duration {
	d, err := time.ParseDuration(os.Getenv("VPNPANEL_BACKUP_INTERVAL"))
	if err != nil || d < minimumInterval {
		return minimumInterval
	}
	return d
}

type Archive struct {
	ID       string
	Received int64
	Expires  int64
	Size     int
	Pinned   bool
}

func Archives(db *sql.DB) ([]Archive, error) {
	rows, err := db.Query("SELECT id,received,expires,length(body),pinned FROM archives ORDER BY received DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Archive{}
	for rows.Next() {
		var a Archive
		if err = rows.Scan(&a.ID, &a.Received, &a.Expires, &a.Size, &a.Pinned); err != nil {
			return nil, err
		}
		list = append(list, a)
	}
	return list, rows.Err()
}
func latest(tx *sql.Tx) (string, int64, error) {
	var id string
	var at int64
	err := tx.QueryRow("SELECT id,received FROM archives ORDER BY received DESC LIMIT 1").Scan(&id, &at)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	return id, at, err
}

// All retention decisions use the receiving machine's clock. Only a
// successful insertion may collect expired objects, never the latest one.
func retain(tx *sql.Tx, raw []byte, now int64) error {
	if len(raw) < 48 || len(raw) > archiveLimit {
		return errors.New("недопустимый размер архива")
	}
	id := hash(raw)
	last, at, err := latest(tx)
	if err != nil {
		return err
	}
	if last == id {
		return nil
	}
	if last != "" && now-at < int64(minimumInterval/time.Second) {
		return errors.New("слишком частая запись архива")
	}
	if _, err = tx.Exec("DELETE FROM archives WHERE pinned=0 AND expires<=? AND id<>?", now, last); err != nil {
		return err
	}
	// A long quiet period must not leave the last good version unprotected.
	if _, err = tx.Exec("UPDATE archives SET expires=max(expires,?+days*86400) WHERE id=?", now, last); err != nil {
		return err
	}
	var size int64
	if err = tx.QueryRow("SELECT coalesce(sum(length(body)),0) FROM archives").Scan(&size); err != nil {
		return err
	}
	if size+int64(len(raw)) > 128<<20 {
		return errors.New("хранилище архивов заполнено")
	}
	days := 1
	for _, tier := range []struct{ period, keep int }{{1, 7}, {7, 28}, {30, 90}} {
		res, err := tx.Exec("INSERT INTO archive_schedule VALUES(?,?) ON CONFLICT(days) DO UPDATE SET last=excluded.last WHERE excluded.last-last>=?", tier.keep, now, tier.period*day)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 1 {
			days = tier.keep
		}
	}
	_, err = tx.Exec("INSERT INTO archives(id,received,days,expires,body) VALUES(?,?,?,?,?)", id, now, days, now+int64(days*day), raw)
	return err
}
func createArchive(ctx context.Context, s *store.Store, st State, now int64) error {
	if st.Role != "leader" || len(st.Protection.Owners) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var checked int64
	var previous string
	err = tx.QueryRow("SELECT checked,digest FROM archive_source").Scan(&checked, &previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if now-checked < int64(Interval()/time.Second) {
		return nil
	}
	_, at, err := latest(tx)
	if err != nil {
		return err
	}
	if at != 0 && now-at < int64(minimumInterval/time.Second) {
		return nil
	}
	d := miniDump{Protection: st.Protection, Chain: st.Chain}
	d.Data, err = store.ReadSnapshot(ctx, tx, store.Shared, "")
	if err != nil {
		return err
	}
	rows, err := tx.Query("SELECT id,name,url,api_key FROM panel_nodes ORDER BY id")
	if err != nil {
		return err
	}
	for rows.Next() {
		var p Peer
		if err = rows.Scan(&p.ID, &p.Name, &p.URL, &p.Key); err != nil {
			rows.Close()
			return err
		}
		d.Peers = append(d.Peers, p)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	var self Peer
	if err = tx.QueryRow("SELECT uuid,name,url FROM node_identity").Scan(&self.ID, &self.Name, &self.URL); err != nil {
		return err
	}
	self.Key = os.Getenv("VPNPANEL_NODE_KEY")
	if _, err = self.Validate(); err == nil && len(self.Key) >= 32 {
		d.Peers = append(d.Peers, self)
	}
	var settings []byte
	err = tx.QueryRow("SELECT body FROM subscription_settings").Scan(&settings)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if settings != nil && !json.Valid(settings) {
		return errors.New("повреждены настройки подписки")
	}
	d.Settings = settings
	fingerprint := hash(serial(d))
	if fingerprint == previous {
		if _, err = tx.Exec("UPDATE archive_source SET checked=?", now); err != nil {
			return err
		}
		return tx.Commit()
	}
	d.Created = now
	d.Signature = ed25519.Sign(st.Private, d.message())
	raw := serial(d)
	if len(raw) > expandedLimit {
		return errors.New("архив превышает 64 МиБ")
	}
	cipher, err := seal(st.Protection.last().Encrypt, "archive", raw)
	if err != nil {
		return err
	}
	if err = retain(tx, cipher, now); err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT OR REPLACE INTO archive_source VALUES(1,?,?,?)", now, fingerprint, hash(cipher)); err != nil {
		return err
	}
	return tx.Commit()
}
func replicateArchive(ctx context.Context, s *store.Store, st State, p Peer, remote string, ready bool) error {
	if !ready || len(st.Protection.Owners) == 0 {
		return nil
	}
	var raw []byte
	err := s.DB.QueryRowContext(ctx, "SELECT body FROM archives JOIN archive_source ON archive=archives.id WHERE archive<>?", remote).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	_, err = send(ctx, st, p, packet{Chain: st.Chain, Protection: st.Protection, Archive: raw})
	return err
}

func Configure(s *store.Store, owner Owner) error {
	st, err := Load(s.DB)
	if err != nil {
		return err
	}
	if !st.Writable() {
		return errInvalidRecovery
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if st.Role == "standalone" {
		var id string
		if err = tx.QueryRow("SELECT uuid FROM node_identity").Scan(&id); err != nil {
			return err
		}
		if err = Lead(tx, id); err != nil {
			return err
		}
		var state []byte
		if err = tx.QueryRow("SELECT state FROM control").Scan(&state); err != nil {
			return err
		}
		if err = json.Unmarshal(state, &st); err != nil {
			return err
		}
	}
	if len(st.Protection.Owners) == 0 {
		st.Protection.Origin = st.Chain[0].Public
	}
	st.Protection.Owners = append(st.Protection.Owners, owner)
	if !st.Protection.matches(st.Chain) {
		return errInvalidRecovery
	}
	if _, err = tx.Exec("DELETE FROM archive_source"); err != nil {
		return err
	}
	if err = st.save(tx); err != nil {
		return err
	}
	return tx.Commit()
}
func RecoveryTarget(s *store.Store) (Target, error) {
	st, err := Load(s.DB)
	if err != nil {
		return Target{}, err
	}
	if !st.Protection.valid() {
		return Target{}, errInvalidRecovery
	}
	self, err := s.Identity()
	if err != nil {
		return Target{}, err
	}
	k, err := kem.GenerateKey()
	if err != nil {
		return Target{}, err
	}
	raw, err := k.Bytes()
	if err != nil {
		return Target{}, err
	}
	if _, err = s.DB.Exec("INSERT OR IGNORE INTO recovery_target VALUES(1,?)", raw); err != nil {
		return Target{}, err
	}
	if err = s.DB.QueryRow("SELECT secret FROM recovery_target").Scan(&raw); err != nil {
		return Target{}, err
	}
	k, err = kem.NewPrivateKey(raw)
	if err != nil {
		return Target{}, err
	}
	return Target{self.ID, k.PublicKey().Bytes(), st.Protection}, nil
}

type Pin struct {
	ID        string
	Signature []byte
}

func PinArchive(s *store.Store, p Pin) error {
	st, err := Load(s.DB)
	if err != nil {
		return err
	}
	if !st.Protection.valid() || !ed25519.Verify(st.Protection.last().Verify, []byte("vpnpanel/pin/v1/"+p.ID), p.Signature) {
		return errInvalidRecovery
	}
	res, err := s.DB.Exec("UPDATE archives SET pinned=1 WHERE id=?", p.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("архив не найден")
	}
	return nil
}
func clearAuthority(tx *sql.Tx) error {
	_, err := tx.Exec("DELETE FROM panel_nodes;DELETE FROM receipts;DELETE FROM handoff;DELETE FROM archive_source;DELETE FROM recovery_target;DELETE FROM external_usage")
	return err
}
func Restore(ctx context.Context, s *store.Store, raw []byte) error {
	st, err := Load(s.DB)
	if err != nil {
		return err
	}
	self, err := s.Identity()
	if err != nil {
		return err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var secret []byte
	if err = tx.QueryRow("SELECT secret FROM recovery_target").Scan(&secret); err != nil {
		return err
	}
	var r restoration
	cipher, ok := bytes.CutPrefix(raw, []byte(restoreMagic))
	if !ok {
		return errInvalidRecovery
	}
	if err = openBox(secret, "restore", cipher, &r); err != nil {
		return err
	}
	p := r.Protection
	if !st.Protection.valid() || !p.valid() || !p.extends(st.Protection) || len(st.Protection.Owners) != len(p.Owners) {
		return errInvalidRecovery
	}
	if p.Reset.Epoch <= st.Protection.Reset.Epoch || p.Reset.Key != len(p.Owners)-1 || p.Reset.Root.ID != self.ID {
		return errInvalidRecovery
	}
	if len(r.Private) != ed25519.PrivateKeySize || !bytes.Equal(r.Private.Public().(ed25519.PublicKey), p.Reset.Root.Public) {
		return errInvalidRecovery
	}
	if !ed25519.Verify(p.last().Verify, r.message(), r.Signature) {
		return errInvalidRecovery
	}
	if err = clearAuthority(tx); err != nil {
		return err
	}
	for _, peer := range r.Peers {
		if _, err = peer.Validate(); err != nil || peer.ID == self.ID {
			return errInvalidRecovery
		}
		if _, err = tx.Exec("INSERT INTO panel_nodes(id,name,url,api_key) VALUES(?,?,?,?)", peer.ID, peer.Name, peer.URL, peer.Key); err != nil {
			return err
		}
	}
	if err = r.Data.Apply(ctx, tx, store.Shared, ""); err != nil {
		return err
	}
	if err = restoreSettings(ctx, tx, r.Settings); err != nil {
		return err
	}
	next := State{Role: "leader", Private: r.Private, Chain: []appointment{p.Reset.Root}, Protection: p}
	if err = next.save(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func restoreSettings(ctx context.Context, tx *sql.Tx, raw json.RawMessage) error {
	var publicURL string
	err := tx.QueryRowContext(ctx, "SELECT coalesce(json_extract(CAST(body AS TEXT),'$.public_url'),'') FROM subscription_settings WHERE id=1").Scan(&publicURL)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	next := subscription.Defaults()
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		if publicURL == "" {
			_, err = tx.ExecContext(ctx, "DELETE FROM subscription_settings")
			return err
		}
	} else if err := json.Unmarshal(raw, &next); err != nil {
		return err
	}
	next.PublicURL = publicURL
	body, err := json.Marshal(next)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT OR REPLACE INTO subscription_settings(id,body) VALUES(1,?)", string(body))
	return err
}
