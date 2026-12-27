package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"vpnpanel/internal/assignment"
	"vpnpanel/internal/store"
)

func TestXrayConfigReplacesOnlyThisNodesConfig(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	if _, err = s.DB.Exec(`INSERT INTO templates(id,name,kind,body) VALUES('shared','Other','server','{}');
 INSERT INTO node_config(id,template_id) VALUES(1,'shared')`); err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB.Exec("UPDATE xray_control SET enabled=0 WHERE id=1"); err != nil {
		t.Fatal(err)
	}
	router := testRoutes(t.Context(), s)
	request := func(method, source string, status int) string {
		t.Helper()
		payload, err := json.Marshal(map[string]string{"body": source})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(method, "/api/xray-config", strings.NewReader(string(payload)))
		req.Header.Set("X-Panel-Request", "1")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body.String())
		}
		var result struct{ Body string }
		if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		return result.Body
	}
	if got := request("GET", "", 200); got != "{}" {
		t.Fatalf("existing server config was not loaded: %q", got)
	}
	request("PUT", `{"inbounds":[]}`, 200)
	first, _ := assignment.ActiveConfig(t.Context(), s)
	if !first.Ready || first.TemplateID == "shared" {
		t.Fatalf("first apply: %+v", first)
	}
	var enabled bool
	if err = s.DB.QueryRow("SELECT enabled FROM xray_control WHERE id=1").Scan(&enabled); err != nil || enabled {
		t.Fatalf("saving the config changed the Xray switch: enabled=%v err=%v", enabled, err)
	}
	const latest = `{"inbounds":[],"outbounds":[]}`
	request("PUT", latest, 200)
	request("PUT", `{"port":"&MISSING"}`, 400)
	request("PUT", `{"broken":`, 400)
	request("PUT", `{"inbounds":[{"listen":"INBOUND_IP"}]}`, 400)
	request("PUT", `{"realitySettings":{"shortIds":["SHORT_ID"]}}`, 400)
	state, _ := assignment.ActiveConfig(t.Context(), s)
	if !state.Ready || state.TemplateID != first.TemplateID || request("GET", "", 200) != latest {
		t.Fatal("failed save changed the active source")
	}
	var old string
	if err = s.DB.QueryRow("SELECT body FROM templates WHERE id='shared'").Scan(&old); err != nil || old != "{}" {
		t.Fatal("shared template overwritten")
	}
}
