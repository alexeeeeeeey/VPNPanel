package cluster

import (
	"bytes"
	"compress/gzip"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hpke"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"vpnpanel/internal/store"
)

const restoreMagic = "VPNPANEL-RESTORE-1\n"

var kem = hpke.DHKEM(ecdh.X25519())
var errInvalidRecovery = errors.New("неверный ключ, подпись или поколение восстановления")

// Owner keys are independent of the operating signing key. The first
// owner identifies the cluster. Each subsequent pair requires the previous owner.
type Owner struct {
	Encrypt       []byte
	Verify        ed25519.PublicKey
	Authorization []byte
}
type Secret struct {
	Decrypt []byte
	Seed    []byte
}
type Reset struct {
	Epoch     int64
	Root      appointment
	Key       int
	Signature []byte
}
type Protection struct {
	Owners []Owner
	Origin ed25519.PublicKey
	Reset  Reset
}

func serial(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return data
}
func hash(raw []byte) string         { return fmt.Sprintf("%x", sha256.Sum256(raw)) }
func (p Protection) cluster() string { return hash(serial(p.Owners[0])) }
func (p Protection) last() Owner     { return p.Owners[len(p.Owners)-1] }
func (p Protection) resetMessage() []byte {
	r := p.Reset
	r.Signature = nil
	return append([]byte("vpnpanel/reset/v1/"+p.cluster()+"/"), serial(r)...)
}
func (k Owner) Fingerprint() string { return hash(k.rotation()) }
func (k Owner) rotation() []byte {
	k.Authorization = nil
	return append([]byte("vpnpanel/rotate/v1/"), serial(k)...)
}
func (p Protection) valid() bool {
	if len(p.Owners) == 0 || len(p.Origin) != ed25519.PublicKeySize {
		return false
	}
	for i, k := range p.Owners {
		if len(k.Verify) != ed25519.PublicKeySize {
			return false
		}
		if _, err := kem.NewPublicKey(k.Encrypt); err != nil {
			return false
		}
		if i == 0 && len(k.Authorization) != 0 {
			return false
		}
		if i > 0 && !ed25519.Verify(p.Owners[i-1].Verify, k.rotation(), k.Authorization) {
			return false
		}
	}
	r := p.Reset
	if r.Epoch == 0 {
		return true
	}
	return r.Epoch > 0 && r.Key >= 0 && r.Key < len(p.Owners) && ed25519.Verify(p.Owners[r.Key].Verify, p.resetMessage(), r.Signature)
}
func (p Protection) matches(chain []appointment) bool {
	if !p.valid() || len(chain) == 0 || !(State{}).accept(chain) {
		return false
	}
	if p.Reset.Epoch == 0 {
		return bytes.Equal(p.Origin, chain[0].Public)
	}
	return bytes.Equal(serial(p.Reset.Root), serial(chain[0]))
}
func (p Protection) extends(old Protection) bool {
	return len(p.Owners) >= len(old.Owners) && bytes.Equal(old.Origin, p.Origin) && bytes.Equal(serial(old.Owners), serial(p.Owners[:len(old.Owners)]))
}

// A reset starts an independent chain. No number of ordinary handoffs
// can outrank an owner signature. Only advance after verifying the sender.
func (s *State) authority(in packet) (bool, error) {
	p := in.Protection
	old := s.Protection
	if len(p.Owners) == 0 {
		if len(old.Owners) > 0 {
			return false, errInvalidRecovery
		}
		return false, nil
	}
	if !p.matches(in.Chain) {
		return false, errInvalidRecovery
	}
	if len(old.Owners) > 0 {
		if !p.extends(old) || p.Reset.Epoch < old.Reset.Epoch {
			return false, errInvalidRecovery
		}
		if p.Reset.Epoch > old.Reset.Epoch {
			if p.Reset.Key < len(old.Owners)-1 {
				return false, errInvalidRecovery
			}
			*s = State{Role: "worker", Protection: p}
			return true, nil
		}
		if !bytes.Equal(serial(p.Reset), serial(old.Reset)) {
			return false, errInvalidRecovery
		}
	}
	s.Protection = p
	return false, nil
}
func seal(public []byte, domain string, data []byte) ([]byte, error) {
	k, err := kem.NewPublicKey(public)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err = gz.Write(data); err != nil {
		return nil, err
	}
	if err = gz.Close(); err != nil {
		return nil, err
	}
	return hpke.Seal(k, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte("vpnpanel/"+domain+"/v1"), buf.Bytes())
}
func openBox(private []byte, domain string, cipher []byte, v any) error {
	k, err := kem.NewPrivateKey(private)
	if err != nil {
		return err
	}
	raw, err := hpke.Open(k, hpke.HKDFSHA256(), hpke.AES256GCM(), []byte("vpnpanel/"+domain+"/v1"), cipher)
	if err != nil {
		return errInvalidRecovery
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	defer gz.Close()
	raw, err = io.ReadAll(io.LimitReader(gz, expandedLimit+1))
	if err != nil || len(raw) > expandedLimit {
		return errInvalidRecovery
	}
	return json.Unmarshal(raw, v)
}

type miniDump struct {
	Protection Protection
	Chain      []appointment
	Data       store.Snapshot
	Peers      []Peer
	Settings   json.RawMessage
	Created    int64
	Signature  []byte
}

func (d miniDump) message() []byte {
	d.Signature = nil
	return []byte("vpnpanel/archive/v1/" + hash(serial(d)))
}

type Target struct {
	ID         string
	Public     []byte
	Protection Protection
}
type restoration struct {
	Protection Protection
	Private    ed25519.PrivateKey
	Data       store.Snapshot
	Peers      []Peer
	Settings   json.RawMessage
	Signature  []byte
}

func (r restoration) message() []byte {
	r.Signature = nil
	return []byte("vpnpanel/restore/v1/" + hash(serial(r)))
}
func (k Secret) signer() (ed25519.PrivateKey, error) {
	if len(k.Seed) != ed25519.SeedSize {
		return nil, errInvalidRecovery
	}
	return ed25519.NewKeyFromSeed(k.Seed), nil
}
func (k Secret) owner() (Owner, error) {
	priv, err := k.signer()
	if err != nil {
		return Owner{}, err
	}
	dec, err := kem.NewPrivateKey(k.Decrypt)
	if err != nil {
		return Owner{}, err
	}
	return Owner{Encrypt: dec.PublicKey().Bytes(), Verify: priv.Public().(ed25519.PublicKey)}, nil
}
func generate() (Secret, error) {
	dec, err := kem.GenerateKey()
	if err != nil {
		return Secret{}, err
	}
	raw, err := dec.Bytes()
	if err != nil {
		return Secret{}, err
	}
	_, sign, err := ed25519.GenerateKey(nil)
	if err != nil {
		return Secret{}, err
	}
	return Secret{raw, sign.Seed()}, nil
}
func decryptDump(secret Secret, raw []byte) (miniDump, error) {
	var d miniDump
	if err := openBox(secret.Decrypt, "archive", raw, &d); err != nil {
		return d, err
	}
	owner, err := secret.owner()
	if err != nil || !d.Protection.matches(d.Chain) || !bytes.Equal(d.Protection.last().Verify, owner.Verify) || !ed25519.Verify(d.Chain[len(d.Chain)-1].Public, d.message(), d.Signature) {
		return d, errInvalidRecovery
	}
	return d, nil
}
func prepare(d miniDump, t Target, owner Secret, exclude map[string]bool) ([]byte, error) {
	p := t.Protection
	sign, err := owner.signer()
	if err != nil || !p.valid() || !p.extends(d.Protection) || !bytes.Equal(sign.Public().(ed25519.PublicKey), p.last().Verify) || !nodeID.MatchString(t.ID) {
		return nil, errInvalidRecovery
	}
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	epoch := max(time.Now().UnixMilli(), p.Reset.Epoch+1, d.Protection.Reset.Epoch+1)
	p.Reset = Reset{Epoch: epoch, Root: appointment{ID: t.ID, Public: pub}, Key: len(p.Owners) - 1}
	p.Reset.Signature = ed25519.Sign(sign, p.resetMessage())
	r := restoration{Protection: p, Private: priv, Data: d.Data, Settings: d.Settings}
	for _, peer := range d.Peers {
		if peer.ID != t.ID && !exclude[peer.ID] {
			r.Peers = append(r.Peers, peer)
		}
	}
	r.Signature = ed25519.Sign(sign, r.message())
	cipher, err := seal(t.Public, "restore", serial(r))
	if err != nil {
		return nil, err
	}
	return append([]byte(restoreMagic), cipher...), nil
}
