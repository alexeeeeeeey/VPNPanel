package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"vpnpanel/internal/store"
)

func TestOpenAndRenderLiteralTemplate(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DB.Close() })
	router := testRoutes(t.Context(), s)
	request := func(path string, body any, want int) string {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest("POST", path, strings.NewReader(string(payload)))
		req.Header.Set("X-Panel-Request", "1")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	raw := `{"inbounds":[],"api":{"services":["StatsService"]}}`
	if _, err := s.DB.Exec("INSERT INTO templates VALUES(?, ?, ?, ?); INSERT INTO node_config VALUES(1, ?)", "stats", "Stats", "server", raw, "stats"); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest("GET", "/api/xray-config", nil))
	var source struct{ Body string }
	if err := json.Unmarshal(w.Body.Bytes(), &source); err != nil || w.Code != 200 {
		t.Fatalf("load config: HTTP %d: %v", w.Code, err)
	}
	out := request("/api/render", map[string]string{"kind": "server", "body": source.Body}, 200)
	if !strings.Contains(out, "StatsService") {
		t.Fatal("service missing from HTTP render")
	}
	request("/api/render", map[string]string{"kind": "server", "body": `{"inbounds":[],$STATS}`}, 400)
}
