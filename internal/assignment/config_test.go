package assignment

import (
	"path/filepath"
	"testing"

	"vpnpanel/internal/store"
)

func TestAssignmentTracksTemplateEdits(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := s.DB.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec("INSERT INTO templates VALUES('base','Base','server',?)", `{"inbounds":[{"listen":"$LISTEN","port":$PORT,"clients":$CLIENTS_MAIN}]}`)
	exec("INSERT INTO node_config VALUES(1,'base')")
	state, out := ActiveConfig(t.Context(), s)
	if state.Ready || state.Error == "" || out != nil {
		t.Fatal("invalid JSON became ready")
	}
	exec("UPDATE templates SET body=? WHERE id='base'", `{"clients":"&CLIENTS_MAIN"}`)
	state, out = ActiveConfig(t.Context(), s)
	if !state.Ready || len(out) == 0 {
		t.Fatal("configured server not ready", state)
	}
	exec("UPDATE templates SET body=? WHERE id='base'", `{"gateway":"&UNKNOWN"}`)
	state, out = ActiveConfig(t.Context(), s)
	if state.Ready || state.Error == "" || out != nil {
		t.Fatal("unknown marker accepted")
	}
}

func TestAssignmentReadFailureIsNotUnassigned(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DB.Close(); err != nil {
		t.Fatal(err)
	}
	state, body := ActiveConfig(t.Context(), s)
	if state.Error == "" || state.Ready || body != nil {
		t.Fatalf("database error hidden: %+v", state)
	}
}
