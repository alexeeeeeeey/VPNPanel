package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"vpnpanel/internal/httpx"
)

func TestUserCommands(t *testing.T) {
	const id = "fa6bd25b-5ec7-4a04-afb3-e02cd943e980"
	for _, tc := range []struct {
		command string
		enabled bool
	}{
		{"user-enable", true},
		{"user-disable", false},
	} {
		t.Run(tc.command, func(t *testing.T) {
			method, path, payload, err := request([]string{tc.command, id})
			if err != nil {
				t.Fatal(err)
			}
			var body struct{ Enabled bool }
			if err := json.Unmarshal(payload, &body); err != nil {
				t.Fatal(err)
			}
			if method != "PATCH" || path != "users/"+id || body.Enabled != tc.enabled {
				t.Fatalf("unexpected request: %s %s %s", method, path, payload)
			}
		})
	}
}

func TestInvalidCommandsDoNotReachSSH(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"unknown"},
		{"user-disable", "invalid;id"},
		{"state", "extra"},
		{"render", "client", "unused.json"},
	} {
		if err := Execute("test-host", "127.0.0.1", 9080, "/panel", DefaultAuthFile, args); err == nil {
			t.Fatalf("accepted invalid command: %q", args)
		}
	}
}

func TestEndpoint(t *testing.T) {
	for _, tc := range []struct {
		addr         string
		port         int
		prefix, want string
	}{
		{"127.0.0.2", 8090, "/panel", "http://127.0.0.2:8090/panel/api/"},
		{"::1", 443, "", "http://[::1]:443/api/"},
		{"192.0.2.1", 8090, "", ""},
		{"::1", 65536, "", ""},
		{"127.0.0.1", 8090, "/../bad", ""},
	} {
		got, err := endpoint(tc.addr, tc.port, tc.prefix)
		if got != tc.want || (err != nil) != (tc.want == "") {
			t.Errorf("%+v: got %q, %v", tc, got, err)
		}
	}
}

func TestEncodedTemplateSize(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.json")
	args := []string{"render", "server", path}
	render := func(body string) ([]byte, error) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		_, _, payload, err := request(args)
		return payload, err
	}
	empty, err := render("{}")
	if err != nil {
		t.Fatal(err)
	}
	if data, err := render("{}" + strings.Repeat(" ", httpx.MaxRequestBytes-len(empty))); err != nil || len(data) != httpx.MaxRequestBytes {
		t.Fatal(len(data), err)
	}
	for _, body := range []string{strings.Repeat(" ", httpx.MaxRequestBytes), strings.Repeat("\n", httpx.MaxRequestBytes/2)} {
		if _, err := render(body); err == nil {
			t.Fatal("escaped request exceeded API limit")
		}
	}
}
