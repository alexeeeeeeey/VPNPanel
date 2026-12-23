package config

import (
	"encoding/json"
	"testing"
)

func TestClientMarkersOnlyReplaceWholeValues(t *testing.T) {
	user := User{Enabled: true, UUID: "main", LimitedUUID: "limited"}
	out, err := RenderClient(`{"main":"&UUID","limited":"&UUID_LIMITED","literal":"https://host/?a=$PORT&UUID"}`, user)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]string
	if err = json.Unmarshal(out, &got); err != nil || got["main"] != "main" || got["limited"] != "limited" || got["literal"] != "https://host/?a=$PORT&UUID" {
		t.Fatalf("unexpected client config %s: %v", out, err)
	}
}

func TestRejectRawFragmentsAndDuplicateKeys(t *testing.T) {
	for _, raw := range []string{`{"a":1,$EXTRA}`, `{"policy":{"x":1,"x":2}}`, `{"clients":"&HOST"}`} {
		if _, err := Render(raw, nil); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
