package subscription

import (
	"encoding/base64"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"vpnpanel/internal/store"
)

func TestSubscriptionUserinfo(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	_, err = s.DB.Exec(`INSERT INTO users(id,name,uuid,limited_uuid,sub_id,limited_bytes,expires_at) VALUES
 ('u','Alice','m','l','alice',10737418240,4102444800),
 ('v','Bob','m2','l2','bob',0,0)`)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := s.AddTraffic(t.Context(), now.AddDate(0, 0, -40), []store.TrafficDelta{{UserID: "u", LimitedUp: 99}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddTraffic(t.Context(), now, []store.TrafficDelta{{UserID: "u", MainUp: 80, MainDown: 90, LimitedUp: 5, LimitedDown: 30}}, nil); err != nil {
		t.Fatal(err)
	}
	const description = "Первая строка\n\nТретья строка"
	sub := New(s, Settings{Enabled: true, Path: "/sub", Description: description})
	for _, method := range []string{"GET", "HEAD"} {
		w := httptest.NewRecorder()
		sub.ServeHTTP(w, httptest.NewRequest(method, "/sub/alice", nil))
		if got := w.Header().Get("Announce"); got != "base64:"+base64.StdEncoding.EncodeToString([]byte(description)) {
			t.Fatalf("%s lost multiline description: %q", method, got)
		}
		if got := w.Header().Get("Subscription-Userinfo"); w.Code != 200 || got != "upload=5; download=30; total=10737418240; expire=4102444800" {
			t.Fatalf("%s returned %d and %q", method, w.Code, got)
		}
	}
	w := httptest.NewRecorder()
	sub.ServeHTTP(w, httptest.NewRequest("GET", "/sub/bob", nil))
	if got := w.Header().Get("Subscription-Userinfo"); w.Code != 200 || got != "upload=0; download=0; total=0; expire=0" {
		t.Fatalf("unlimited subscription returned %d and %q", w.Code, got)
	}
}
