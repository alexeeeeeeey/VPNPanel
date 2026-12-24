package cluster

import (
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
)

type Connection struct {
	Peer
	Leader string `json:"leader_public"`
}

func (s State) LeaderPublic() string {
	key := s.Trusted
	if len(s.Chain) > 0 {
		key = s.Chain[len(s.Chain)-1].Public
	}
	return base64.StdEncoding.EncodeToString(key)
}

func (s State) ConnectionCode(p Peer, prefix string) (string, error) {
	u, err := p.Validate()
	if err != nil || u.Path != prefix {
		return "", errors.New("укажите URL панели с её базовым путём")
	}
	if s.LeaderPublic() == "" {
		return "", errors.New("сначала задайте публичный ключ головной панели")
	}
	raw, err := json.Marshal(Connection{p, s.LeaderPublic()})
	return base64.RawURLEncoding.EncodeToString(raw), err
}

func TrustLeader(db *sql.DB, public string) error {
	key, err := base64.StdEncoding.Strict().DecodeString(public)
	if err != nil || len(key) != ed25519.PublicKeySize || base64.StdEncoding.EncodeToString(key) != public {
		return errors.New("нужен публичный ключ Ed25519 в Base64")
	}
	result, err := db.Exec("UPDATE control SET state=json_set(state,'$.Trusted',?) WHERE id=1 AND role='standalone'", public)
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errors.New("менять доверенный ключ можно только до привязки")
	}
	return nil
}

func InitLeader(db *sql.DB, id string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = Lead(tx, id); err != nil {
		return err
	}
	return tx.Commit()
}
