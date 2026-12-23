package metrics

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"net"
	"slices"
	"sync"
	"time"
)

type ProviderSettings struct {
	Limit     int64  `json:"limit_bytes"`
	Direction string `json:"direction"`
	Interface string `json:"interface"`
	ResetDay  int    `json:"reset_day"`
}

type ProviderUsage struct {
	ProviderSettings
	Used  int64 `json:"used_bytes"`
	Since int64 `json:"since"`
}

func (u ProviderUsage) blocked() bool { return u.Limit > 0 && u.Used >= u.Limit }

type ProviderStatus struct {
	ProviderUsage
	Blocked    bool     `json:"blocked"`
	Managed    bool     `json:"managed"`
	Interfaces []string `json:"interfaces"`
	Error      string   `json:"error"`
}

type providerCheckpoint struct {
	ProviderUsage
	Counters map[string][2]uint64
	Boot     string
	Checked  int64
}

type ProviderMeter struct {
	mu         sync.Mutex
	db         *sql.DB
	state      providerCheckpoint
	managed    bool
	available  []string
	saveFailed bool
	changed    chan struct{}
	boot       string
}

func NewProviderMeter(db *sql.DB, managed bool) (*ProviderMeter, error) {
	m := &ProviderMeter{db: db, managed: managed, changed: make(chan struct{}, 1), boot: bootID()}
	m.state.Direction = "both"
	var raw string
	err := db.QueryRow("SELECT body FROM provider_quota WHERE id=1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(raw), &m.state); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *ProviderMeter) Changed() <-chan struct{} { return m.changed }
func (m *ProviderMeter) Blocked() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.blocked()
}

func (m *ProviderMeter) Status() ProviderStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status()
}

func (m *ProviderMeter) status() ProviderStatus {
	result := ProviderStatus{ProviderUsage: m.state.ProviderUsage, Managed: m.managed, Blocked: m.state.blocked(), Interfaces: append([]string{}, m.available...)}
	switch {
	case m.saveFailed:
		result.Error = "Не удалось сохранить расход на диск"
	case len(m.available) == 0:
		result.Error = "Сетевые счётчики недоступны"
	case result.Interface != "" && !slices.Contains(m.available, result.Interface):
		result.Error = "Интерфейс недоступен, учёт приостановлен"
	}
	return result
}

var moscow = time.FixedZone("MSK", 3*3600)

func lastReset(now time.Time, day int) int64 {
	now = now.In(moscow)
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, moscow)
	boundary := func(month time.Time) time.Time {
		last := month.AddDate(0, 1, -1).Day()
		return month.AddDate(0, 0, min(day, last)-1)
	}
	if start := boundary(first); !start.After(now) {
		return start.Unix()
	}
	return boundary(first.AddDate(0, -1, 0)).Unix()
}

// Keep the last reading across panel restarts and temporary link outages.
// A reset counter starts at zero; a newly selected interface gets a baseline.
func (s *providerCheckpoint) sample(now time.Time, boot string, counters map[string][2]uint64) {
	if s.Since == 0 {
		s.Since = now.Unix()
	}
	if s.ResetDay > 0 {
		if start := lastReset(now, s.ResetDay); start > s.Checked && s.Checked != 0 {
			s.Used = 0
			s.Since = start
			s.Counters = nil
		}
	}
	if s.Counters == nil {
		s.Counters = make(map[string][2]uint64)
	}
	if boot != "" && s.Boot != "" && s.Boot != boot {
		for name := range s.Counters {
			s.Counters[name] = [2]uint64{}
		}
	}
	for name, pair := range counters {
		if s.Interface != "" && s.Interface != name {
			continue
		}
		if old, ok := s.Counters[name]; ok {
			for i, n := range pair {
				if (i == 0 && s.Direction == "tx") || (i == 1 && s.Direction == "rx") {
					continue
				}
				if n >= old[i] {
					n -= old[i]
				}
				s.Used += int64(min(n, uint64(math.MaxInt64-s.Used)))
			}
		}
		s.Counters[name] = pair
	}
	s.Checked = now.Unix()
	s.Boot = boot
}

func (m *ProviderMeter) save(ctx context.Context, s providerCheckpoint) error {
	body, err := json.Marshal(s)
	if err != nil {
		return err
	}
	_, err = m.db.ExecContext(ctx, "INSERT INTO provider_quota(id,body) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET body=excluded.body", string(body))
	return err
}

func (m *ProviderMeter) notify(wasBlocked bool) {
	if wasBlocked != m.state.blocked() {
		select {
		case m.changed <- struct{}{}:
		default:
		}
	}
}

func (m *ProviderMeter) sample(ctx context.Context, active []net.Interface) map[string][2]uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	counters := networkCounters(active)
	m.available = slices.Sorted(maps.Keys(counters))
	wasBlocked := m.state.blocked()
	m.state.sample(time.Now(), m.boot, counters)
	m.notify(wasBlocked)
	err := m.save(ctx, m.state)
	if err != nil && !m.saveFailed && ctx.Err() == nil {
		log.Printf("provider quota: %v", err)
	}
	m.saveFailed = err != nil
	return counters
}

var ErrInvalidQuota = errors.New("некорректные параметры лимита провайдера")

func (m *ProviderMeter) Configure(ctx context.Context, settings ProviderSettings, used *int64) (ProviderStatus, error) {
	if settings.Limit < 0 || used != nil && *used < 0 || settings.ResetDay < 0 || settings.ResetDay > 31 || !slices.Contains([]string{"rx", "tx", "both"}, settings.Direction) {
		return ProviderStatus{}, ErrInvalidQuota
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, active := interfaces()
	counters := networkCounters(active)
	if settings.Interface != "" && settings.Interface != m.state.Interface {
		if _, ok := counters[settings.Interface]; !ok {
			return ProviderStatus{}, fmt.Errorf("%w: интерфейс недоступен", ErrInvalidQuota)
		}
	}
	now := time.Now()
	next := m.state
	next.Counters = maps.Clone(m.state.Counters)
	// Settle the old selection before changing the tariff. A manual correction
	// replaces only the provider total, never the Xray user counters.
	next.sample(now, m.boot, counters)
	if settings.Interface != next.Interface || settings.Direction != next.Direction || used != nil {
		next.Counters = nil
	}
	next.ProviderSettings = settings
	if used != nil {
		next.Used = *used
		if *used == 0 {
			next.Since = now.Unix()
		}
	}
	next.sample(now, m.boot, counters)
	if err := m.save(ctx, next); err != nil {
		return ProviderStatus{}, err
	}
	wasBlocked := m.state.blocked()
	m.state = next
	m.available = slices.Sorted(maps.Keys(counters))
	m.saveFailed = false
	m.notify(wasBlocked)
	return m.status(), nil
}
