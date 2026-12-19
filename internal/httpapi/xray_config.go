package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"vpnpanel/internal/assignment"
	"vpnpanel/internal/config"
	"vpnpanel/internal/httpx"
	"vpnpanel/internal/store"
)

func mountXrayConfig(r chi.Router, s *store.Store, apiAddress string) {
	type source struct {
		Body string `json:"body"`
	}
	r.Get("/xray-config", func(w http.ResponseWriter, req *http.Request) {
		var current source
		err := s.DB.QueryRowContext(req.Context(), `SELECT t.body FROM node_config n JOIN templates t ON t.id=n.template_id WHERE n.id=1 AND t.kind='server'`).Scan(&current.Body)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			httpx.Fail(w, 500, "Не удалось загрузить конфиг Xray")
			return
		}
		httpx.Write(w, 200, map[string]string{"body": current.Body, "api_address": apiAddress})
	})
	r.Put("/xray-config", func(w http.ResponseWriter, req *http.Request) {
		var input source
		if !httpx.Read(w, req, &input) {
			return
		}
		ctx := req.Context()
		_, values, err := assignment.Variables(ctx, s)
		if err != nil {
			httpx.Fail(w, 500, "Не удалось прочитать переменные")
			return
		}
		missing, err := config.Missing(input.Body, values)
		if err != nil {
			httpx.Fail(w, 400, err.Error())
			return
		}
		if len(missing) > 0 {
			httpx.Fail(w, 400, "Заполните переменные "+strings.Join(missing, ", "))
			return
		}
		users, err := s.Users(ctx)
		if err != nil {
			httpx.Fail(w, 500, "Не удалось прочитать пользователей")
			return
		}
		if _, err = config.RenderWithVariables(input.Body, "server", users, nil, values); err != nil {
			httpx.Fail(w, 400, err.Error())
			return
		}
		identity, err := s.Identity()
		if err != nil {
			httpx.Fail(w, 500, "Не удалось определить узел")
			return
		}
		// Templates replicate globally. Never overwrite another node's shared source.
		id := "xray-" + identity.ID
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			httpx.Fail(w, 500, "Не удалось начать запись")
			return
		}
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, `INSERT INTO templates(id,name,kind,body) VALUES(?, 'Xray','server',?) ON CONFLICT(id) DO UPDATE SET body=excluded.body`, id, input.Body)
		if err == nil {
			_, err = tx.ExecContext(ctx, `INSERT INTO node_config(id,template_id) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET template_id=excluded.template_id`, id)
		}
		if err != nil || tx.Commit() != nil {
			httpx.Fail(w, 500, "Не удалось сохранить конфиг Xray")
			return
		}
		httpx.Write(w, 200, input)
	})
}
