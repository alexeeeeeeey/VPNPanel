package assignment

import (
	"context"
	"database/sql"
	"errors"

	"vpnpanel/internal/config"
	"vpnpanel/internal/store"
)

func LegacyVariables(ctx context.Context, s *store.Store, body string) (map[string]any, error) {
	names, err := config.Requirements(body)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	var raw string
	err = s.DB.QueryRowContext(ctx, "SELECT body FROM panel_variables WHERE id=1").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return config.Decode(raw)
}

type State struct {
	TemplateID string   `json:"template_id"`
	Missing    []string `json:"missing"`
	Ready      bool     `json:"ready"`
	Error      string   `json:"error,omitempty"`
}

func ActiveConfig(ctx context.Context, s *store.Store) (State, []byte) {
	state := State{Missing: []string{}}
	err := s.DB.QueryRowContext(ctx, "SELECT template_id FROM node_config WHERE id=1").Scan(&state.TemplateID)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		state.Error = "Не удалось прочитать назначение"
		return state, nil
	}
	if state.TemplateID == "" {
		return state, nil
	}
	var body, kind string
	if err = s.DB.QueryRowContext(ctx, "SELECT body,kind FROM templates WHERE id=?", state.TemplateID).Scan(&body, &kind); err != nil || kind != "server" {
		state.Error = "Серверный конфиг недоступен"
		return state, nil
	}
	values, err := LegacyVariables(ctx, s, body)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	state.Missing, err = config.Missing(body, values)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	if len(state.Missing) > 0 {
		return state, nil
	}
	users, err := s.Users(ctx)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	out, err := config.RenderLegacy(body, users, values)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	state.Ready = true
	return state, out
}
