package config

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMonthlyQuotaOnlyRemovesLimitedIdentity(t *testing.T) {
	users := []User{{ID: "user", UUID: "main", LimitedUUID: "limited", Enabled: true, LimitedBytes: 100, QuotaLimited: 100}}
	out, err := Render(`{"main":"&CLIENTS_MAIN","limited":"&CLIENTS_LIMITED"}`, users)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Main    []any
		Limited []any
	}
	if json.Unmarshal(out, &result) != nil || len(result.Main) != 1 || len(result.Limited) != 0 {
		t.Fatalf("wrong quota enforcement: %s", out)
	}
	users[0].QuotaLimited = 99
	out, err = Render(`{"clients":"&CLIENTS_LIMITED"}`, users)
	if err != nil || !strings.Contains(string(out), `"limited"`) {
		t.Fatal("limited identity blocked below quota", err)
	}
}

func TestRenderIndependentCredentials(t *testing.T) {
	u := User{ID: "person", UUID: "main-id", LimitedUUID: "limited-id", Enabled: true}
	users := []User{u, {ID: "disabled", UUID: "excluded", LimitedUUID: "also-excluded", Enabled: false}}
	out, err := Render(`{"main":"&CLIENTS_MAIN","limited":"&CLIENTS_LIMITED","large":9007199254740993}`, users)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Main []struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		}
		Limited []struct {
			ID string `json:"id"`
		}
	}
	if err := json.Unmarshal(out, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Main) != 1 || len(result.Limited) != 1 || result.Main[0].ID != u.UUID || result.Limited[0].ID != u.LimitedUUID || result.Main[0].Email != "person.main" {
		t.Fatalf("incorrect account isolation: %s", out)
	}
}

func TestRejectInvalidTemplates(t *testing.T) {
	for _, raw := range []string{`[]`, `null`, `{} {}`, `{"id":"&UNKNOWN"}`, `{"&UUID":"value"}`} {
		if _, err := Render(raw, nil); err == nil {
			t.Errorf("accepted invalid template %s", raw)
		}
	}
	out, err := Render(`{"clients":"&CLIENTS_MAIN"}`, nil)
	if err != nil || !strings.Contains(string(out), `[]`) {
		t.Fatalf("empty clients must be an array: %s, %v", out, err)
	}
}

func TestValidateTemplatePlaceholders(t *testing.T) {
	for _, src := range []string{`{"remarks":"PROFILE_NAME"}`, `{"outbounds":[{"address":"SERVER_ADDRESS"}]}`, `{"publicKey":"PUBLIC_KEY"}`, `{"id":"&CLIENTS_MAIN"}`} {
		if err := ValidateTemplate(src, "client"); err == nil {
			t.Errorf("accepted %s", src)
		}
	}
	if err := ValidateTemplate(`{"tag":"PUBLIC_KEY","remarks":"My PROFILE_NAME","id":"&UUID_LIMITED"}`, "client"); err != nil {
		t.Fatal(err)
	}
}
