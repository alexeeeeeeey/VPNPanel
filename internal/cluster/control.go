package cluster

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type remoteKey struct{}

func Remote(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), remoteKey{}, true))
}
func IsRemote(r *http.Request) bool { return r.Context().Value(remoteKey{}) == true }

type appointment struct {
	ID        string
	Public    ed25519.PublicKey
	Signature []byte
}
type State struct {
	Trusted    ed25519.PublicKey `json:",omitempty"`
	Protection Protection
	Role       string
	Private    ed25519.PrivateKey
	Chain      []appointment
	Pending    *Peer
	Next       *appointment
}

func (s State) Writable() bool { return s.Role == "standalone" || s.Role == "leader" }
func Load(db *sql.DB) (State, error) {
	var s State
	var raw []byte
	var role string
	if err := db.QueryRow("SELECT role,state FROM control WHERE id=1").Scan(&role, &raw); err != nil {
		return s, err
	}
	err := json.Unmarshal(raw, &s)
	if err == nil && len(s.Protection.Owners) > 0 && len(s.Protection.last().Verify) == 0 {
		return State{}, errors.New("неподдерживаемый формат ключа восстановления в базе")
	}
	s.Role = role
	return s, err
}
func (s State) save(tx *sql.Tx) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = tx.Exec("UPDATE control SET role=?,state=? WHERE id=1", s.Role, raw)
	return err
}
func Lead(tx *sql.Tx, id string) error {
	var role string
	var pinned bool
	if err := tx.QueryRow("SELECT role,json_extract(state,'$.Trusted') IS NOT NULL FROM control").Scan(&role, &pinned); err != nil {
		return err
	}
	if role == "leader" {
		return nil
	}
	if pinned || role != "standalone" {
		return errors.New("already joined")
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return err
	}
	return (State{Role: "leader", Private: priv, Chain: []appointment{{ID: id, Public: pub}}}).save(tx)
}
func (a appointment) message(epoch int) []byte {
	return []byte(fmt.Sprintf("appoint/%d/%s/%x", epoch, a.ID, a.Public))
}
func (s State) accept(chain []appointment) bool {
	if len(chain) == 0 || len(chain) < len(s.Chain) {
		return false
	}
	for i, a := range chain {
		if len(a.Public) != ed25519.PublicKeySize || !nodeID.MatchString(a.ID) {
			return false
		}
		if i < len(s.Chain) {
			old := s.Chain[i]
			if old.ID != a.ID || !bytes.Equal(old.Public, a.Public) {
				return false
			}
		} else if i > 0 && !ed25519.Verify(chain[i-1].Public, a.message(i), a.Signature) {
			return false
		}
	}
	return true
}

const Limit = 8 << 20

func body(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, Limit+1))
	r.Body.Close()
	if err != nil || len(raw) > Limit {
		return nil, errors.New("invalid request size")
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return raw, nil
}
func message(id, method, path, stamp string, data []byte) []byte {
	return []byte(fmt.Sprintf("request/%s/%s/%s/%s/%x", id, method, path, stamp, sha256.Sum256(data)))
}
func (s State) Sign(r *http.Request, id, endpoint string) error {
	if len(s.Private) != ed25519.PrivateKeySize {
		return errors.New("no signing key")
	}
	raw, err := body(r)
	if err != nil {
		return err
	}
	stamp := time.Now().UTC().Format(time.RFC3339Nano)
	r.Header.Set("X-Control-Time", stamp)
	r.Header.Set("X-Control-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(s.Private, message(id, r.Method, endpoint, stamp, raw))))
	return nil
}
func Verify(r *http.Request, id string, key ed25519.PublicKey) bool {
	stamp := r.Header.Get("X-Control-Time")
	at, err := time.Parse(time.RFC3339Nano, stamp)
	if err != nil || time.Since(at).Abs() > time.Minute {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(r.Header.Get("X-Control-Signature"))
	if err != nil {
		return false
	}
	raw, err := body(r)
	return err == nil && len(key) == ed25519.PublicKeySize && ed25519.Verify(key, message(id, r.Method, strings.TrimPrefix(r.URL.Path, "/api/"), stamp, raw), sig)
}
func (s State) Authorized(r *http.Request, id string) bool {
	if s.Role == "standalone" {
		return r.URL.Path == "/api/status" && Verify(r, id, s.Trusted)
	}
	return s.Role == "worker" && len(s.Chain) > 0 && Verify(r, id, s.Chain[len(s.Chain)-1].Public)
}

// Request timestamps bound retention. Persist accepted signatures across restarts.
func Remember(db *sql.DB, r *http.Request) bool {
	now := time.Now().Unix()
	if _, err := db.Exec("DELETE FROM accepted_commands WHERE expires<?", now); err != nil {
		return false
	}
	_, err := db.Exec("INSERT INTO accepted_commands VALUES(?,?)", r.Header.Get("X-Control-Signature"), now+121)
	return err == nil
}
