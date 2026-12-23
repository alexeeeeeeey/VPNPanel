package xray

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"vpnpanel/internal/store"
)

type trafficBatch struct {
	id     string
	at     time.Time
	deltas []store.TrafficDelta
}

type Collector struct {
	binary, address string
	pollMu          sync.Mutex
	pending         *trafficBatch
	mu              sync.Mutex
	LastPoll        int64  `json:"last_poll"`
	Error           string `json:"error"`
	OnlineError     string `json:"online_error"`
}

type UsageStatus struct {
	LastPoll    int64  `json:"last_poll"`
	Error       string `json:"error"`
	OnlineError string `json:"online_error"`
}

func (c *Collector) Address() string { return c.address }

func (collector *Collector) Status() UsageStatus {
	collector.mu.Lock()
	defer collector.mu.Unlock()
	return UsageStatus{collector.LastPoll, collector.Error, collector.OnlineError}
}

func xrayJSON(ctx context.Context, binary, address, command string, args ...string) ([]byte, error) {
	query, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	argv := append([]string{"api", command, "--server=" + address, "-json"}, args...)
	output, err := exec.CommandContext(query, binary, argv...).Output()
	if err != nil {
		return nil, fmt.Errorf("команда Xray %s: %w", command, err)
	}
	return output, nil
}

func emailUser(email string) (string, string, bool) {
	id, credential, found := strings.Cut(email, ".")
	return id, credential, found && (credential == "main" || credential == "limited")
}

func counterValue(raw json.RawMessage) (int64, error) {
	// Protobuf JSON omits scalar fields whose value is zero.
	if len(raw) == 0 {
		return 0, nil
	}
	var text string
	if len(raw) > 0 && raw[0] == '"' {
		if err := json.Unmarshal(raw, &text); err != nil {
			return 0, err
		}
	} else {
		text = string(raw)
	}
	value, err := strconv.ParseInt(text, 10, 64)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("invalid traffic counter")
	}
	return value, nil
}

func NewCollector(binary, address string) *Collector {
	if binary == "" {
		binary = "xray"
	}
	return &Collector{binary: binary, address: address}
}

func (c *Collector) flush(ctx context.Context, s *store.Store) error {
	batch := c.pending
	if batch == nil {
		return nil
	}
	if err := s.AddTrafficBatch(ctx, batch.at, batch.deltas, batch.id); err != nil {
		return err
	}
	c.pending = nil
	return nil
}

func (c *Collector) collectCounters(ctx context.Context, s *store.Store) (map[string]*store.TrafficDelta, error) {
	if err := c.flush(ctx, s); err != nil {
		return nil, err
	}
	users, err := s.Users(ctx)
	if err != nil {
		return nil, err
	}
	deltas := map[string]*store.TrafficDelta{}
	observed := map[string]bool{}
	for _, user := range users {
		deltas[user.ID] = &store.TrafficDelta{UserID: user.ID}
	}
	output, err := xrayJSON(ctx, c.binary, c.address, "statsquery", "-pattern", "user>>>", "-reset")
	if err != nil {
		return nil, err
	}
	var response struct {
		Stat []struct {
			Name  string
			Value json.RawMessage
		}
	}
	if err = json.Unmarshal(output, &response); err != nil {
		return nil, err
	}
	for _, stat := range response.Stat {
		parts := strings.Split(stat.Name, ">>>")
		if len(parts) != 4 || parts[0] != "user" || parts[2] != "traffic" {
			continue
		}
		id, credential, ok := emailUser(parts[1])
		if !ok || deltas[id] == nil {
			continue
		}
		value, err := counterValue(stat.Value)
		if err != nil {
			return nil, err
		}
		observed[id] = true
		delta := deltas[id]
		switch credential + "." + parts[3] {
		case "main.uplink":
			delta.MainUp += value
		case "main.downlink":
			delta.MainDown += value
		case "limited.uplink":
			delta.LimitedUp += value
		case "limited.downlink":
			delta.LimitedDown += value
		}
	}
	// Persist reset counters before making another network request.
	list := make([]store.TrafficDelta, 0, len(deltas))
	for id, delta := range deltas {
		if observed[id] {
			list = append(list, *delta)
		}
	}
	if len(list) > 0 {
		c.pending = &trafficBatch{id: store.UUID(), at: time.Now(), deltas: list}
		if err = c.flush(ctx, s); err != nil {
			return nil, err
		}
	}
	return deltas, nil
}

func (c *Collector) poll(ctx context.Context, s *store.Store) (string, error) {
	c.pollMu.Lock()
	if ctx.Err() != nil {
		c.pollMu.Unlock()
		return "", ctx.Err()
	}
	// Once the reset starts, finish reading and saving its response even during shutdown.
	counters, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	deltas, err := c.collectCounters(counters, s)
	cancel()
	c.pollMu.Unlock()
	if err != nil {
		return "", err
	}
	if ctx.Err() != nil {
		return "", nil
	}
	output, err := xrayJSON(ctx, c.binary, c.address, "statsonlineiplist", "-all")
	if err != nil {
		return err.Error(), nil
	}
	var online struct {
		Users []struct {
			Email string
			IPs   []struct {
				IP            string
				LastSeen      json.RawMessage `json:"lastSeen"`
				LastSeenSnake json.RawMessage `json:"last_seen"`
			}
		}
	}
	if err = json.Unmarshal(output, &online); err != nil {
		return err.Error(), nil
	}
	ips := []store.IPObservation{}
	for _, user := range online.Users {
		id, credential, ok := emailUser(user.Email)
		if !ok || deltas[id] == nil {
			continue
		}
		for _, ip := range user.IPs {
			raw := ip.LastSeen
			if len(raw) == 0 {
				raw = ip.LastSeenSnake
			}
			seen, err := counterValue(raw)
			if err == nil {
				ips = append(ips, store.IPObservation{UserID: id, Credential: credential, IP: ip.IP, LastSeenAt: seen})
			}
		}
	}
	return "", s.AddTraffic(ctx, time.Now(), nil, ips)
}

func (c *Collector) beforeStop(s *store.Store) {
	if c.address == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if _, err := c.collectCounters(ctx, s); err != nil {
		log.Printf("Xray final traffic collection: %v", err)
	}
}

func (collector *Collector) Run(ctx context.Context, s *store.Store) {
	if collector.address == "" {
		collector.mu.Lock()
		collector.Error = "API статистики Xray не настроен"
		collector.mu.Unlock()
		return
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		onlineError, err := collector.poll(ctx, s)
		collector.mu.Lock()
		collector.OnlineError = onlineError
		if err != nil {
			collector.Error = err.Error()
		} else {
			collector.Error = ""
			collector.LastPoll = time.Now().Unix()
		}
		collector.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
