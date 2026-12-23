package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"vpnpanel/internal/metrics"
	"vpnpanel/internal/store"
	"vpnpanel/internal/subscription"
	"vpnpanel/internal/update"
	"vpnpanel/internal/xray"
)

func testRoutes(ctx context.Context, s *store.Store) *chi.Mux {
	meter, err := metrics.NewProviderMeter(s.DB, false)
	if err != nil {
		panic(err)
	}
	runtime, err := xray.NewRuntime(s.DB)
	if err != nil {
		panic(err)
	}
	return New(Dependencies{Store: s, Provider: meter, Subscriptions: subscription.Start(ctx, s),
		Sample: metrics.NewSampler(ctx, ".", s, meter), Runtime: runtime, Collector: &xray.Collector{},
		Context: ctx, Updater: update.New("0.1.0-dev", "")})
}

func TestUpdateStatusDoesNotRequireRepositoryConfiguration(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DB.Close() })
	w := httptest.NewRecorder()
	testRoutes(t.Context(), s).ServeHTTP(w, httptest.NewRequest("GET", "/api/update-status", nil))
	var state update.Status
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil || state.Current != "0.1.0-dev" {
		t.Fatalf("update status unavailable: %d %s", w.Code, w.Body.String())
	}
}

func TestTrafficPeriods(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	router := chi.NewRouter()
	mountActivity(router, s)
	for period, count := range map[string]int{"": 720, "24h": 24, "7d": 168, "30d": 720, "31d": 744, "365d": 365, "unknown": 0} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest("GET", "/traffic?period="+period, nil))
		if count == 0 {
			if w.Code != 400 {
				t.Fatalf("unknown period returned %d", w.Code)
			}
			continue
		}
		var series store.TrafficSeries
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &series) != nil || len(series.Points) != count || len(series.Nodes) != 1 {
			t.Fatalf("invalid response for %q: status %d, points %d", period, w.Code, len(series.Points))
		}
	}
}

func TestProviderQuotaAPI(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	router := testRoutes(t.Context(), s)
	put := func(body string, want int) metrics.ProviderStatus {
		t.Helper()
		r := httptest.NewRequest("PUT", "/api/provider-quota", strings.NewReader(body))
		r.Header.Set("X-Panel-Request", "1")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("unexpected response %d: %s", w.Code, w.Body.String())
		}
		var status metrics.ProviderStatus
		if want == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
				t.Fatal(err)
			}
		}
		return status
	}
	put(`{"direction":"tx","limit_bytes":-1}`, 400)
	put(`{"direction":"both","limit_bytes":50,"reset_day":32}`, 400)
	put(`{"direction":"rx","limit_bytes":50,"used_bytes":-2}`, 400)
	status := put(`{"direction":"both","limit_bytes":50,"used_bytes":51,"reset_day":15}`, 200)
	if !status.Blocked || status.Used != 51 || status.ResetDay != 15 {
		t.Fatalf("invalid status: %+v", status)
	}
	status = put(`{"direction":"tx","limit_bytes":50,"used_bytes":0}`, 200)
	if status.Blocked || status.Used != 0 {
		t.Fatalf("reset failed: %+v", status)
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
}

func (w *deadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	w.deadline = deadline
	return nil
}

func TestPromotionExtendsOnlyItsOwnDeadline(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.DB.Close()
	for _, path := range []string{"/api/nodes/target/promote", "/api/nodes"} {
		promote := strings.HasSuffix(path, "/promote")
		w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		var called bool
		handler := controlAccess(s)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			called = true
			deadline, ok := r.Context().Deadline()
			if ok != promote || w.deadline.IsZero() == promote {
				t.Fatalf("unexpected deadlines for %s", path)
			}
			if promote && (deadline.Before(time.Now().Add(24*time.Second)) || !deadline.Before(w.deadline) || time.Until(w.deadline) >= time.Minute) {
				t.Fatalf("invalid transfer deadlines: %v, %v", deadline, w.deadline)
			}
		}))
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, path, nil))
		if !called {
			t.Fatalf("%s: %s", path, w.Body.String())
		}
	}
}

func TestRecoveryNotExposedOverHTTP(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	router := testRoutes(t.Context(), s)
	for _, path := range []string{"", "/files/id", "/target", "/key", "/pin", "/restore"} {
		for _, method := range []string{http.MethodGet, http.MethodPost} {
			req := httptest.NewRequest(method, "/api/recovery"+path, nil)
			req.Header.Set("X-Panel-Request", "1")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			if w.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d", method, req.URL.Path, w.Code)
			}
		}
	}
}
