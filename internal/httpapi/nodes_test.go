package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"vpnpanel/internal/access"
	"vpnpanel/internal/cluster"
	"vpnpanel/internal/store"
)

func TestNodeProxyRoutesOnlyPanelOperations(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.Method + " " + r.URL.Path))
	}))
	t.Cleanup(remote.Close)
	router := chi.NewRouter()
	s, err := store.Open(filepath.Join(t.TempDir(), "nodes.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DB.Close() })
	if _, err := s.DB.Exec("INSERT INTO panel_nodes(id,name,url) VALUES(?,?,?)", "test", "Test node", remote.URL); err != nil {
		t.Fatal(err)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err = cluster.Lead(tx, store.UUID()); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	router.Route("/api", func(r chi.Router) { mountNodes(r, s.DB) })
	for _, check := range []struct {
		method, endpoint, remoteRoute string
		status                        int
	}{
		{"GET", "status", "GET /node-api/status", 200},
		{"GET", "logs", "GET /node-api/logs", 200},
		{"PUT", "runtime", "PUT /node-api/runtime", 200},
		{"GET", "provider-quota", "GET /node-api/provider-quota", 200},
		{"PUT", "provider-quota", "PUT /node-api/provider-quota", 200},
		{"POST", "templates", "", 404},
		{"GET", "update-status", "GET /node-api/update-status", 200},
		{"POST", "update", "POST /node-api/update", 200},
		{"POST", "users", "", 404},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(check.method, "/api/nodes/test/"+check.endpoint, nil))
		if w.Code != check.status || check.status == 200 && w.Body.String() != check.remoteRoute {
			t.Errorf("%s %s: status %d, forwarded %q", check.method, check.endpoint, w.Code, w.Body.String())
		}
	}
}

func TestNodeInventoryAndScopedAccess(t *testing.T) {
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-Control-Signature") == "" {
			t.Error("expected signed status probe without bearer")
		}
		_, _ = w.Write([]byte(`{"node_id":"fa6bd25b-5ec7-4a04-afb3-e02cd943e980"}`))
	}))
	t.Cleanup(remote.Close)

	t.Setenv("VPNPANEL_MTLS_PROXY_KEY", strings.Repeat("a", 64))
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.DB.Close() })
	panel, err := access.New(testRoutes(t.Context(), s), "/panel")
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body, auth string, want int) string {
		t.Helper()
		body = strings.ReplaceAll(body, "https://node.example/panel", remote.URL+"/panel")
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("X-Panel-Request", "1")
		req.RemoteAddr = "127.0.0.1:12345"
		switch auth {
		case "admin":
			req.Header.Set("X-Panel-Proxy-Key", strings.Repeat("a", 64))
			req.Header.Set("X-Panel-CLI", "1")
		case "peer":
			req.Header.Set("Authorization", "Bearer "+strings.Repeat("h", 32))
		}
		w := httptest.NewRecorder()
		panel.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: status %d, expected %d", method, path, w.Code, want)
		}
		return w.Body.String()
	}
	call("GET", "/panel/node-api/status", "", "", 403)
	call("GET", "/panel/node-api/status", "", "peer", 403)
	call("GET", "/panel/api/nodes", "", "peer", 404)
	call("POST", "/panel/api/nodes/local/leader", "", "admin", 200)
	st, err := cluster.Load(s.DB)
	if err != nil {
		t.Fatal(err)
	}
	peer := cluster.Peer{ID: "fa6bd25b-5ec7-4a04-afb3-e02cd943e980", Name: "peer-1", URL: remote.URL + "/panel"}
	code, err := st.ConnectionCode(peer, "/panel")
	if err != nil {
		t.Fatal(err)
	}
	created := call("POST", "/panel/api/nodes", `{"code":"`+code+`"}`, "admin", 200)
	var record struct{ ID string }
	if json.Unmarshal([]byte(created), &record) != nil || len(record.ID) != 36 {
		t.Fatal("expected UUID for node connection")
	}
	if data := call("GET", "/panel/api/nodes", "", "admin", 200); !strings.Contains(data, "peer-1") || !strings.Contains(data, st.LeaderPublic()) {
		t.Fatal("invalid node inventory response")
	}
	path := "/panel/api/nodes/" + record.ID
	call("PUT", path, `{"name":"Новое имя","url":"https://node.example/panel"}`, "admin", 200)
	if data := call("GET", "/panel/api/nodes", "", "admin", 200); !strings.Contains(data, record.ID) || !strings.Contains(data, "Новое имя") {
		t.Fatal("rename changed node identity")
	}
	call("DELETE", path, "", "admin", 200)
	call("DELETE", path, "", "admin", 404)
}

func TestWorkerCannotMutateOrPromote(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "worker.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	if _, err = s.DB.Exec("UPDATE control SET role='worker'"); err != nil {
		t.Fatal(err)
	}
	router := testRoutes(t.Context(), s)
	for _, path := range []string{"users", "templates", "nodes", "nodes/another/promote", "control"} {
		req := httptest.NewRequest("POST", "/api/"+path, nil)
		req.Header.Set("X-Panel-Request", "1")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != 403 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
	}
}
