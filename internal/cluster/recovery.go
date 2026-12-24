package cluster

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"vpnpanel/internal/store"
)

var errInvalidRecovery = errors.New("неверный ключ, подпись или поколение восстановления")

// Owner keys are independent of the operating signing key. The first
// owner identifies the cluster. Each subsequent pair requires the previous owner.
type Owner struct {
	Verify        ed25519.PublicKey `json:"signing_key"`
	Authorization []byte
}
type Secret struct {
	Seed []byte
}
type Reset struct {
	Request   string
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
	return append([]byte("vpnpanel/reset/v2/"+p.cluster()+"/"), serial(r)...)
}
func (k Owner) Fingerprint() string { return hash(k.rotation()) }
func (k Owner) rotation() []byte {
	k.Authorization = nil
	return append([]byte("vpnpanel/rotate/v2/"), serial(k)...)
}
func (p Protection) valid() bool {
	if len(p.Owners) == 0 || len(p.Origin) != ed25519.PublicKeySize {
		return false
	}
	for i, k := range p.Owners {
		if len(k.Verify) != ed25519.PublicKeySize {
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
	if r.Epoch < 0 || r.Key < 0 || r.Key >= len(p.Owners) || len(r.Request) != 64 {
		return false
	}
	if len(r.Root.Public) != ed25519.PublicKeySize || !nodeID.MatchString(r.Root.ID) {
		return false
	}
	return ed25519.Verify(p.Owners[r.Key].Verify, p.resetMessage(), r.Signature)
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
	return []byte("vpnpanel/archive/v2/" + hash(serial(d)))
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
	return Owner{Verify: priv.Public().(ed25519.PublicKey)}, nil
}
func generate() (Secret, error) {
	_, sign, err := ed25519.GenerateKey(nil)
	if err != nil {
		return Secret{}, err
	}
	return Secret{Seed: sign.Seed()}, nil
}

func encodeDump(d miniDump) ([]byte, error) {
	raw := serial(d)
	if len(raw) > expandedLimit {
		return nil, errors.New("архив превышает 64 МиБ")
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	if _, err := gz.Write(raw); err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func readDump(raw []byte) (miniDump, error) {
	var d miniDump
	if len(raw) > archiveLimit {
		return d, errInvalidRecovery
	}
	gz, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return d, errors.New("нужен подписанный gzip-архив VPNPanel")
	}
	defer gz.Close()
	data, err := io.ReadAll(io.LimitReader(gz, expandedLimit+1))
	if err != nil || len(data) > expandedLimit || json.Unmarshal(data, &d) != nil {
		return miniDump{}, errInvalidRecovery
	}
	if !d.Protection.matches(d.Chain) || !ed25519.Verify(d.Chain[len(d.Chain)-1].Public, d.message(), d.Signature) {
		return miniDump{}, errInvalidRecovery
	}
	return d, nil
}

// Only the public request leaves the node. Its hash binds approval to this
// archive, the excluded peers and the authority in effect when it was selected.
type Target struct {
	ID         string
	Public     ed25519.PublicKey
	Protection Protection
	Archive    string
	Created    int64
	Exclude    []string
}
type pendingRecovery struct {
	Private ed25519.PrivateKey
	Dump    []byte
	Exclude []string
}

func (r pendingRecovery) target(id string, p Protection) (Target, miniDump, error) {
	d, err := readDump(r.Dump)
	if err != nil {
		return Target{}, d, err
	}
	if len(r.Private) != ed25519.PrivateKeySize || !p.valid() || !p.extends(d.Protection) || p.Reset.Epoch < d.Protection.Reset.Epoch {
		return Target{}, d, errInvalidRecovery
	}
	for _, excluded := range r.Exclude {
		if !slices.ContainsFunc(d.Peers, func(peer Peer) bool { return peer.ID == excluded }) {
			return Target{}, d, fmt.Errorf("неизвестный UUID %q", excluded)
		}
	}
	return Target{ID: id, Public: r.Private.Public().(ed25519.PublicKey), Protection: p, Archive: hash(r.Dump), Created: d.Created, Exclude: r.Exclude}, d, nil
}
func signTarget(t Target, owner Secret) (Reset, error) {
	p := t.Protection
	sign, err := owner.signer()
	if err != nil || !p.valid() || !bytes.Equal(sign.Public().(ed25519.PublicKey), p.last().Verify) || !nodeID.MatchString(t.ID) || len(t.Public) != ed25519.PublicKeySize || len(t.Archive) != 64 {
		return Reset{}, errInvalidRecovery
	}
	epoch := max(time.Now().UnixMilli(), p.Reset.Epoch+1)
	p.Reset = Reset{Request: hash(serial(t)), Epoch: epoch, Root: appointment{ID: t.ID, Public: t.Public}, Key: len(p.Owners) - 1}
	p.Reset.Signature = ed25519.Sign(sign, p.resetMessage())
	return p.Reset, nil
}
