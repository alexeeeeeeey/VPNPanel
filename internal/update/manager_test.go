package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func fixture(t *testing.T, version string, validChecksum bool) (*Manager, string) {
	t.Helper()
	executable := filepath.Join(t.TempDir(), "vpnpanel")
	if err := os.WriteFile(executable, []byte("old binary"), 0755); err != nil {
		t.Fatal(err)
	}
	m := New(version, executable)
	m.platform, m.arch = "linux", "amd64"
	m.status.Installable = true
	binary := []byte("new binary")
	hash := sha256.Sum256(binary)
	digest := hex.EncodeToString(hash[:])
	if !validChecksum {
		digest = strings.Repeat("0", 64)
	}
	base := "https://github.com/" + Repository + "/releases/download/v1.1.0/"
	r := release{Tag: "v1.1.0", Assets: []asset{{Name: "vpnpanel-linux-amd64", URL: base + "vpnpanel-linux-amd64"}, {Name: "SHA256SUMS", URL: base + "SHA256SUMS"}}}
	raw, _ := json.Marshal(r)
	m.client = &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.String() {
		case latestURL, releasesURL + "tags/v1.1.0":
			body = string(raw)
		case base + "SHA256SUMS":
			body = fmt.Sprintf("%s  vpnpanel-linux-amd64\n", digest)
		case base + "vpnpanel-linux-amd64":
			body = string(binary)
		default:
			t.Errorf("unexpected URL: %s", req.URL)
			body = ""
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
	})}
	m.verify = func(ctx context.Context, path, version string) error {
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if string(data) != "new binary" || version != "v1.1.0" {
			return fmt.Errorf("unexpected staged binary")
		}
		return nil
	}
	return m, executable
}

func installChecked(ctx context.Context, m *Manager) error {
	state, err := m.Check(ctx)
	if err != nil || !state.Available {
		return err
	}
	if err := m.Start(ctx, state.Latest, func() error { return nil }); err != nil {
		return err
	}
	m.Wait()
	if msg := m.Status().Error; msg != "" {
		return fmt.Errorf("install: %s", msg)
	}
	return nil
}

func TestInstallVerifiesAndReplacesBinary(t *testing.T) {
	m, executable := fixture(t, "v1.0.0", true)
	if err := installChecked(t.Context(), m); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(executable)
	if err != nil || string(data) != "new binary" {
		t.Fatalf("binary not replaced: %s, %v", data, err)
	}
	select {
	case <-m.Restart():
	default:
		t.Fatal("restart not requested")
	}
	if !m.Status().Updating {
		t.Fatal("installation must stay locked until restart")
	}
	if err := m.Start(t.Context(), "v1.1.0", func() error { return nil }); err == nil {
		t.Fatal("duplicate installation accepted")
	}
}
func TestFailedVerificationPreservesRunningBinary(t *testing.T) {
	for _, failure := range []string{"checksum", "version"} {
		t.Run(failure, func(t *testing.T) {
			m, executable := fixture(t, "v1.0.0", failure != "checksum")
			if failure == "version" {
				m.verify = func(context.Context, string, string) error { return fmt.Errorf("invalid executable") }
			}
			if err := installChecked(t.Context(), m); err == nil {
				t.Fatal("invalid release installed")
			}
			data, _ := os.ReadFile(executable)
			if string(data) != "old binary" {
				t.Fatal("running binary overwritten")
			}
			select {
			case <-m.Restart():
				t.Fatal("restart after failure")
			default:
			}
			if m.Status().Updating || m.Status().Error == "" {
				t.Fatal("failure not recorded")
			}
		})
	}
}
func TestNoDowngrade(t *testing.T) {
	for _, version := range []string{"v1.1.0", "v2.0.0"} {
		m, executable := fixture(t, version, true)
		if err := installChecked(t.Context(), m); err != nil {
			t.Fatal(err)
		}
		data, _ := os.ReadFile(executable)
		if string(data) != "old binary" || m.Status().Updating {
			t.Fatal("equal or older release installed")
		}
	}
}
func TestManualCheckRefreshesMissingRelease(t *testing.T) {
	m := New("v1.0.0", "")
	calls := 0
	m.client = &http.Client{Transport: transportFunc(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 404, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}
	for i := 0; i < 2; i++ {
		state, err := m.Check(t.Context())
		if err != nil || state.Available || state.Latest != "" {
			t.Fatalf("unexpected state: %+v %v", state, err)
		}
	}
	if calls != 2 {
		t.Fatalf("requests: %d", calls)
	}
}
func TestCheckRetriesIncompleteRelease(t *testing.T) {
	m, _ := fixture(t, "v0.0.3+ui.00e3b88e", true)
	complete := m.client.Transport
	m.client.Transport = transportFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"tag_name":"v1.1.0","assets":[]}`))}, nil
	})
	state, err := m.Check(t.Context())
	if err == nil || state.Available || state.Latest != "v1.1.0" || !strings.Contains(state.Error, "vpnpanel-linux-amd64") {
		t.Fatalf("unexpected incomplete release: %+v", state)
	}
	m.client.Transport = complete
	state, err = m.Check(t.Context())
	if err != nil || !state.Available || state.Error != "" {
		t.Fatalf("complete release not detected: %+v", state)
	}
}

func TestOnlyStableNewerVersions(t *testing.T) {
	for _, tc := range []struct {
		latest, current string
		want            bool
	}{
		{"v1.2.0", "v1.1.0", true}, {"1.2.0", "1.1.0", true},
		{"v1.2.0-rc.1", "v1.1.0", false}, {"v1.1.0", "v1.1.0", false},
		{"garbage", "v1.1.0", false}, {"v1.0.0", "v2.0.0", false},
	} {
		if got := newer(tc.latest, tc.current); got != tc.want {
			t.Fatalf("newer(%q,%q)=%v", tc.latest, tc.current, got)
		}
	}
}
func TestRejectExternalAssetURL(t *testing.T) {
	m := New("v1.0.0", "")
	for _, address := range []string{"http://github.com/" + Repository + "/releases/download/v1/a", "https://example.com/a", "https://github.com/another/repo/releases/download/v1/a"} {
		if _, err := m.download(t.Context(), address, 100); err == nil {
			t.Fatalf("accepted %s", address)
		}
	}
}

func TestCancellationPreservesRunningBinary(t *testing.T) {
	m, executable := fixture(t, "v1.0.0", true)
	ctx, cancel := context.WithCancel(t.Context())
	m.verify = func(context.Context, string, string) error {
		cancel()
		return nil
	}
	if err := installChecked(ctx, m); err == nil {
		t.Fatal("cancelled installation completed")
	}
	data, _ := os.ReadFile(executable)
	if string(data) != "old binary" {
		t.Fatal("binary replaced during shutdown")
	}
	entries, err := os.ReadDir(filepath.Dir(executable))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary update not cleaned up: %v, %v", entries, err)
	}
}

func TestScheduledCheckOnlyDiscoversReleasesOnLeader(t *testing.T) {
	m, executable := fixture(t, "v1.0.0", true)
	transport := m.client.Transport
	requests := 0
	m.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		return transport.RoundTrip(r)
	})
	m.checkIfDue(t.Context(), func() bool { return false })
	if requests != 0 {
		t.Fatal("worker contacted GitHub")
	}
	for range 2 {
		m.checkIfDue(t.Context(), func() bool { return true })
	}
	m.Wait()
	data, err := os.ReadFile(executable)
	if err != nil || string(data) != "old binary" || requests != 1 || !m.Status().Available || m.Status().Updating {
		t.Fatalf("scheduled check: requests=%d state=%+v binary=%q err=%v", requests, m.Status(), data, err)
	}
}

func TestStartRequiresCheckedVersionAndDurableQueue(t *testing.T) {
	m, _ := fixture(t, "v1.0.0", true)
	if _, err := m.Check(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := m.Start(t.Context(), "v1.2.0", func() error {
		t.Fatal("queued unchecked version")
		return nil
	}); err == nil {
		t.Fatal("accepted unchecked version")
	}
	if err := m.Start(t.Context(), "v1.1.0", func() error { return io.ErrClosedPipe }); err != io.ErrClosedPipe || m.Status().Updating {
		t.Fatalf("failed queue allowed installation: %v %+v", err, m.Status())
	}
}

func TestWorkerInstallsOnlyRequestedTagAndThrottlesFailures(t *testing.T) {
	for _, valid := range []bool{false, true} {
		m, _ := fixture(t, "v1.0.0", valid)
		transport := m.client.Transport
		requests := 0
		m.client.Transport = transportFunc(func(r *http.Request) (*http.Response, error) {
			requests++
			if r.URL.String() == latestURL {
				t.Error("worker asked for latest release")
			}
			return transport.RoundTrip(r)
		})
		for _, target := range []string{"", "v0.9.0", "v1.0.0", "v1.1.0-rc.1"} {
			m.Follow(t.Context(), target)
		}
		m.Wait()
		if requests != 0 {
			t.Fatal("worker downloaded a disallowed release")
		}
		for range 2 {
			m.Follow(t.Context(), "v1.1.0")
			m.Wait()
		}
		status := m.Status()
		if requests != 3 || status.Updating != valid || (status.Error == "") != valid || (len(m.Restart()) == 1) != valid {
			t.Fatalf("valid=%t requests=%d status=%+v", valid, requests, status)
		}
	}
}

func TestReached(t *testing.T) {
	for current, want := range map[string]bool{"": false, "bad": false, "v1.2.0-rc.1": false, "1.2.0": true, "v1.10.0": true} {
		if Reached(current, "v1.2.0") != want {
			t.Errorf("unexpected acknowledgement for %q", current)
		}
	}
}
