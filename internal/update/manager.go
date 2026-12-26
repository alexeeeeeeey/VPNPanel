package update

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

const Repository = "alexeeeeeeey/VPNPanel"
const releasesURL = "https://api.github.com/repos/" + Repository + "/releases/"
const latestURL = releasesURL + "latest"
const maxBinarySize = 128 << 20

type Status struct {
	Current     string `json:"current"`
	Latest      string `json:"latest"`
	Available   bool   `json:"available"`
	Installable bool   `json:"installable"`
	Updating    bool   `json:"updating"`
	LastChecked int64  `json:"last_checked"`
	Error       string `json:"error"`
}
type Manager struct {
	mu         sync.Mutex
	checking   sync.Mutex
	jobs       sync.WaitGroup
	status     Status
	client     *http.Client
	executable string
	platform   string
	arch       string
	verify     func(context.Context, string, string) error
	restart    chan struct{}
	retryAfter time.Time
}

func New(version, executable string) *Manager {
	return &Manager{
		status: Status{Current: version, Installable: runtime.GOOS == "linux" && (runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64")},
		client: &http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 || req.URL.Scheme != "https" {
				return errors.New("недопустимое перенаправление загрузки")
			}
			return nil
		}},
		executable: executable, platform: runtime.GOOS, arch: runtime.GOARCH,
		verify: verifyBinary, restart: make(chan struct{}, 1),
	}
}
func (m *Manager) Status() Status           { m.mu.Lock(); defer m.mu.Unlock(); return m.status }
func (m *Manager) Restart() <-chan struct{} { return m.restart }

func (m *Manager) Wait() { m.jobs.Wait() }

// Run only discovers releases. Recheck the role after leadership transfers.
func (m *Manager) Run(ctx context.Context, isLeader func() bool) {
	if state := m.Status(); !stable(state.Current) || !state.Installable {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		m.checkIfDue(ctx, isLeader)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (m *Manager) checkIfDue(ctx context.Context, isLeader func() bool) {
	state := m.Status()
	if state.Updating || time.Since(time.Unix(state.LastChecked, 0)) < 6*time.Hour || !isLeader() {
		return
	}
	if _, err := m.Check(ctx); err != nil && ctx.Err() == nil {
		log.Printf("panel update check: %v", err)
	}
}

func semVersion(version string) string { return "v" + strings.TrimPrefix(version, "v") }

func stable(version string) bool {
	v := semVersion(version)
	return semver.IsValid(v) && semver.Prerelease(v) == ""
}

// Reached excludes missing or malformed versions from rollout acknowledgements.
func Reached(current, target string) bool {
	want := semVersion(target)
	return semver.IsValid(want) && semver.Compare(semVersion(current), want) >= 0
}

func newer(latest, current string) bool {
	return stable(latest) && semver.IsValid(semVersion(current)) && !Reached(current, latest)
}
func (m *Manager) Check(ctx context.Context) (Status, error) {
	state, _, err := m.checkRelease(ctx, "")
	return state, err
}

type releaseFiles struct {
	name, binaryURL, checksumURL string
}

func (m *Manager) checkRelease(ctx context.Context, target string) (Status, releaseFiles, error) {
	m.checking.Lock()
	defer m.checking.Unlock()
	if state := m.Status(); target == "" && state.Updating {
		return state, releaseFiles{}, nil
	}
	r, err := m.release(ctx, target)
	m.mu.Lock()
	defer m.mu.Unlock()
	// A scheduled check may have been in flight when the operator chose a tag.
	if target == "" && m.status.Updating {
		return m.status, releaseFiles{}, nil
	}
	var files releaseFiles
	available := err == nil && newer(r.Tag, m.status.Current)
	if available && m.status.Installable {
		files.name = "vpnpanel-" + m.platform + "-" + m.arch
		for _, a := range r.Assets {
			switch a.Name {
			case files.name:
				files.binaryURL = a.URL
			case "SHA256SUMS":
				files.checksumURL = a.URL
			}
		}
		if files.binaryURL == "" {
			err = fmt.Errorf("в релизе %s отсутствует %s", r.Tag, files.name)
		} else if files.checksumURL == "" {
			err = fmt.Errorf("в релизе %s отсутствует SHA256SUMS", r.Tag)
		}
	}
	m.status.LastChecked = time.Now().Unix()
	m.status.Latest = r.Tag
	if target != "" {
		m.status.Latest = target
	}
	m.status.Available = available && err == nil
	m.status.Error = ""
	if err != nil {
		m.status.Error = err.Error()
	}
	return m.status, files, err
}

// Start records the selected nodes before the leader can restart. Selecting
// its current version lets a leader catch up newly added or older workers.
func (m *Manager) Start(ctx context.Context, target string, queue func() error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.status.Updating {
		return errors.New("обновление уже выполняется")
	}
	if !stable(target) {
		return errors.New("укажите стабильную версию панели")
	}
	if target == m.status.Current {
		return queue()
	}
	if !m.status.Installable || !m.status.Available || target != m.status.Latest {
		return errors.New("проверьте доступную версию ещё раз")
	}
	if err := queue(); err != nil {
		return err
	}
	m.startLocked(ctx, target)
	return nil
}

// Follow only receives a target from a verified control packet.
func (m *Manager) Follow(ctx context.Context, target string) {
	if target == "" || ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.status.Updating || !m.status.Installable || !newer(target, m.status.Current) {
		return
	}
	if target == m.status.Latest && time.Now().Before(m.retryAfter) {
		return
	}
	m.startLocked(ctx, target)
}

func (m *Manager) startLocked(ctx context.Context, target string) {
	m.status.Updating = true
	m.status.Latest = target
	m.status.Error = ""
	m.jobs.Add(1)
	go func() {
		defer m.jobs.Done()
		if err := m.installClaimed(ctx, target); err != nil && ctx.Err() == nil {
			log.Printf("panel update %s: %v", target, err)
		}
	}()
}
