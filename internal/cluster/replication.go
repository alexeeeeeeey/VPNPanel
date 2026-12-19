package cluster

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpnpanel/internal/store"
)

type replicationPeer struct {
	peer      Peer
	have      store.VersionVector
	due       time.Time
	delay     time.Duration
	running   bool
	lastError string
}

type retryError struct {
	status int
	after  time.Duration
}

func (e retryError) Error() string {
	if e.status == http.StatusRequestEntityTooLarge {
		return fmt.Sprintf("HTTP 413: check proxy request body limit (need %d bytes)", store.ReplicationWireLimit)
	}
	return fmt.Sprintf("HTTP %d", e.status)
}

func retryDelay(value string) time.Duration {
	if seconds, err := strconv.ParseUint(value, 10, 32); err == nil {
		return time.Duration(seconds) * time.Second
	}
	if at, err := http.ParseTime(value); err == nil {
		return max(0, time.Until(at))
	}
	return 0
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
	publish := time.NewTimer(0)
	defer publish.Stop()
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
		case <-publish.C:
			if err := s.PublishTraffic(ctx, time.Now()); err != nil && ctx.Err() == nil {
				log.Printf("publish traffic: %v", err)
			}
			const interval = 5 * time.Minute
			publish.Reset(time.Until(time.Now().Truncate(interval).Add(interval)))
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
				log.Printf("replication peers: %v", err)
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
		if p.lastError != r.err.Error() {
			log.Printf("replication with %q: %v", p.peer.ID, r.err)
		}
		p.lastError = r.err.Error()
		if errors.Is(r.err, store.ErrSnapshotAhead) {
			p.have = nil
		}
		p.delay = min(2*p.delay, 2*time.Minute)
	case r.busy:
		p.lastError = ""
		p.delay = time.Second
	default:
		p.lastError = ""
		p.delay = min(2*p.delay, 20*time.Second)
	}
	if r.err == nil {
		p.have = r.have
	}
	delay := p.delay + time.Duration(rand.Int64N(int64(p.delay/4)))
	var retry retryError
	if errors.As(r.err, &retry) {
		delay = max(delay, retry.after)
	}
	p.due = time.Now().Add(delay)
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

var replicationClient = &http.Client{Transport: Transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func exchange(ctx context.Context, s *store.Store, p Peer, remoteHave store.VersionVector) (store.VersionVector, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	have, err := s.ReplicationVector(ctx)
	if err != nil {
		return nil, false, err
	}
	message := store.ReplicationRequest{Have: have}
	if p.Key != "" && strings.HasPrefix(p.URL, "https://") {
		self, err := s.Identity()
		if err != nil {
			return nil, false, err
		}
		key := os.Getenv("VPNPANEL_NODE_KEY")
		contact := Peer{ID: self.ID, Name: self.Name, URL: self.URL, Key: key}
		if address, err := contact.Validate(); err == nil && address.Scheme == "https" {
			message.Sender = &store.ReplicationContact{Identity: self, Key: key}
		}
	}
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
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusPreconditionFailed:
		return nil, false, store.ErrSnapshotAhead
	default:
		retry := retryError{status: response.StatusCode}
		switch response.StatusCode {
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			retry.after = retryDelay(response.Header.Get("Retry-After"))
		case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusMethodNotAllowed, http.StatusRequestEntityTooLarge:
			retry.after = 2 * time.Minute
		}
		return nil, false, retry
	}
	var reply store.ReplicationRequest
	limited := &io.LimitedReader{R: response.Body, N: store.ReplicationWireLimit + 1}
	decoder := json.NewDecoder(limited)
	if err = decoder.Decode(&reply); err != nil {
		return nil, false, err
	}
	if reply.Have == nil || decoder.Decode(new(any)) != io.EOF || limited.N == 0 {
		return nil, false, fmt.Errorf("invalid replication reply")
	}
	if err = s.ApplyReplication(ctx, reply.Page); err != nil {
		return nil, false, err
	}
	busy := message.Page.More || reply.Page.More || len(message.Page.Operations) > 0 || len(reply.Page.Operations) > 0 || len(message.Page.Traffic) > 0 || len(reply.Page.Traffic) > 0 || remoteHave == nil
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
