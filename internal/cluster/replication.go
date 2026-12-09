package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"vpnpanel/internal/store"
)

type replicationPeer struct {
	peer    Peer
	have    store.VersionVector
	due     time.Time
	delay   time.Duration
	running bool
	failed  bool
}

type exchangeResult struct {
	state *replicationPeer
	have  store.VersionVector
	busy  bool
	err   error
}

func Run(ctx context.Context, s *store.Store) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	compact := time.NewTicker(time.Minute)
	defer compact.Stop()
	const parallel = 4
	results := make(chan exchangeResult, parallel)
	peers := map[string]*replicationPeer{}
	var workers sync.WaitGroup
	defer workers.Wait()
	running := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-compact.C:
			if err := s.CompactReplication(ctx); err != nil && ctx.Err() == nil {
				log.Printf("replication compact: %v", err)
			}
		case result := <-results:
			running--
			result.state.finish(result)
		case now := <-ticker.C:
			if err := s.ReconcileReplicatedUsers(ctx); err != nil && ctx.Err() == nil {
				log.Printf("replication users: %v", err)
			}
			current, err := replicationPeers(ctx, s)
			if err != nil {
				continue
			}
			for id, p := range current {
				state := peers[id]
				if state == nil || (!state.running && state.peer != p) {
					peers[id] = &replicationPeer{peer: p, delay: time.Second}
				}
			}
			for id, state := range peers {
				if _, ok := current[id]; !ok && !state.running {
					delete(peers, id)
				}
			}
			var ready []*replicationPeer
			for id, state := range peers {
				if _, ok := current[id]; !ok || state.running || state.due.After(now) {
					continue
				}
				ready = append(ready, state)
			}
			sort.Slice(ready, func(i, j int) bool {
				if ready[i].due.Equal(ready[j].due) {
					return ready[i].peer.ID < ready[j].peer.ID
				}
				return ready[i].due.Before(ready[j].due)
			})
			for _, state := range ready[:min(len(ready), parallel-running)] {
				state.running = true
				running++
				workers.Go(func() {
					have, busy, err := exchange(ctx, s, state.peer, state.have)
					results <- exchangeResult{state, have, busy, err}
				})
			}
		}
	}
}

func (p *replicationPeer) finish(r exchangeResult) {
	p.running = false
	switch {
	case r.err != nil:
		if !p.failed {
			log.Printf("replication with %q: %v", p.peer.ID, r.err)
		}
		p.failed = true
		p.delay = min(2*p.delay, 2*time.Minute)
	case r.busy:
		p.failed = false
		p.delay = time.Second
	default:
		p.failed = false
		p.delay = min(2*p.delay, 20*time.Second)
	}
	if r.err == nil {
		p.have = r.have
	}
	p.due = time.Now().Add(p.delay + time.Duration(rand.Int64N(int64(p.delay/4))))
}

func replicationPeers(ctx context.Context, s *store.Store) (map[string]Peer, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT id,name,url,api_key FROM panel_nodes UNION ALL SELECT id,name,url,api_key FROM replication_contacts WHERE id NOT IN (SELECT id FROM panel_nodes)")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	peers := map[string]Peer{}
	for rows.Next() {
		var p Peer
		if err := rows.Scan(&p.ID, &p.Name, &p.URL, &p.Key); err != nil {
			return nil, err
		}
		if _, err := p.Validate(); err == nil {
			peers[p.ID] = p
		}
	}
	return peers, rows.Err()
}

var replicationClient = &http.Client{Transport: Transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func exchange(ctx context.Context, s *store.Store, p Peer, remoteHave store.VersionVector) (store.VersionVector, bool, error) {
	have, err := s.ReplicationVector(ctx)
	if err != nil {
		return nil, false, err
	}
	message := store.ReplicationRequest{Have: have}
	if remoteHave != nil {
		message.Page, err = s.ReplicationChanges(ctx, remoteHave)
		if err != nil {
			return nil, false, err
		}
	}
	var raw bytes.Buffer
	encoder := json.NewEncoder(&raw)
	encoder.SetEscapeHTML(false)
	if err = encoder.Encode(message); err != nil {
		return nil, false, err
	}
	if raw.Len() > store.ReplicationWireLimit {
		return nil, false, fmt.Errorf("replication request exceeds wire limit")
	}
	response, err := replicationRequest(ctx, p, &raw)
	if err != nil {
		return nil, false, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	var reply store.ReplicationRequest
	decoder := json.NewDecoder(io.LimitReader(response.Body, store.ReplicationWireLimit+1))
	if err = decoder.Decode(&reply); err != nil {
		return nil, false, err
	}
	if reply.Have == nil || decoder.Decode(new(any)) != io.EOF {
		return nil, false, fmt.Errorf("invalid replication reply")
	}
	if err = s.ApplyReplication(ctx, reply.Page); err != nil {
		return nil, false, err
	}
	busy := message.Page.More || reply.Page.More || len(message.Page.Operations) > 0 || len(reply.Page.Operations) > 0 || remoteHave == nil
	if remoteHave != nil && !message.Page.More && !reply.Page.More {
		if err = clearRemovedPeer(ctx, s, p.ID); err != nil {
			return nil, false, err
		}
	}
	return reply.Have, busy, nil
}

func replicationRequest(ctx context.Context, p Peer, body io.Reader) (*http.Response, error) {
	endpoint := strings.TrimRight(p.URL, "/") + "/api/sync"
	if p.Key != "" {
		endpoint = strings.TrimRight(p.URL, "/") + "/node-api/sync"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return nil, err
	}
	if p.Key != "" {
		req.Header.Set("Authorization", "Bearer "+p.Key)
	}
	req.Header.Set("X-Panel-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	return replicationClient.Do(req)
}

func clearRemovedPeer(ctx context.Context, s *store.Store, id string) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM replication_contacts WHERE id=? AND id NOT IN (SELECT id FROM panel_nodes)", id)
	return err
}
