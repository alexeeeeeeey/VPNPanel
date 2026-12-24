package xray

import (
	"fmt"
	"strings"
	"testing"
)

func TestAddedUsers(t *testing.T) {
	const address = "127.0.0.1:10085"
	const first = `{"email":"a.main","id":"a"}`
	const second = `{"email":"b.main","id":"b"}`
	render := func(clients ...string) string {
		return fmt.Sprintf(`{"api":{"services":["HandlerService"],"listen":"%s"},"inbounds":[{"tag":"main","port":443,"protocol":"vless","settings":{"clients":[%s]}}]}`, address, strings.Join(clients, ","))
	}
	before, after := render(first), render(second, first)
	data, n, ok := addedUsers([]byte(before), []byte(after), address)
	if !ok || n != 1 || strings.Contains(string(data), "a.main") || !strings.Contains(string(data), "b.main") {
		t.Fatalf("delta %s, count %d", data, n)
	}
	if _, n, ok = addedUsers([]byte(after), []byte(render(first, second)), address); !ok || n != 0 {
		t.Fatal("reordering required restart")
	}
	for name, pair := range map[string][2]string{
		"revoked":    {after, before},
		"rotated":    {before, render(second)},
		"port":       {before, strings.Replace(after, "443", "8443", 1)},
		"no handler": {strings.Replace(before, "HandlerService", "StatsService", 1), strings.Replace(after, "HandlerService", "StatsService", 1)},
	} {
		if _, _, ok := addedUsers([]byte(pair[0]), []byte(pair[1]), address); ok {
			t.Errorf("%s should restart", name)
		}
	}
}
