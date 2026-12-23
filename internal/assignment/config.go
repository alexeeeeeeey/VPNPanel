package assignment

import (
	"context"
	"database/sql"
	"errors"

	"vpnpanel/internal/config"
	"vpnpanel/internal/store"
)

type State struct {
	TemplateID string `json:"template_id"`
	Ready      bool   `json:"ready"`
	Error      string `json:"error,omitempty"`
}

func ActiveConfig(ctx context.Context, s *store.Store) (State, []byte) {
	state := State{}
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
	users, err := s.Users(ctx)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	out, err := config.Render(body, users)
	if err != nil {
		state.Error = err.Error()
		return state, nil
	}
	state.Ready = true
	return state, out
}
