package httpapi

import (
	"database/sql"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"vpnpanel/internal/assignment"
	"vpnpanel/internal/config"
	"vpnpanel/internal/httpx"
	"vpnpanel/internal/store"
)

func mountTemplates(r chi.Router, s *store.Store) {
	r.Get("/state", func(w http.ResponseWriter, r *http.Request) {
		users, err := s.Users(r.Context())
		if err != nil {
			httpx.Fail(w, 500, "Не удалось прочитать пользователей")
			return
		}
		templates, err := s.Templates(r.Context())
		if err != nil {
			httpx.Fail(w, 500, "Не удалось прочитать шаблоны")
			return
		}
		httpx.Write(w, 200, map[string]any{"users": users, "templates": templates})
	})
	r.Post("/templates", func(w http.ResponseWriter, r *http.Request) {
		var t store.Template
		if !httpx.Read(w, r, &t) {
			return
		}
		t.Name = strings.TrimSpace(t.Name)
		if strings.HasPrefix(t.ID, "xray-") {
			httpx.Fail(w, 400, "Для Xray используйте конфиг сервера")
			return
		}
		if t.Name == "" || len(t.Name) > 120 || (t.Kind != "client" && t.Kind != "server") {
			httpx.Fail(w, 400, "Укажите имя и тип шаблона")
			return
		}
		if err := config.ValidateTemplate(t.Body, t.Kind); err != nil {
			httpx.Fail(w, 400, err.Error())
			return
		}
		var result sql.Result
		var err error
		if t.ID == "" {
			t.ID = store.UUID()
			result, err = s.DB.ExecContext(r.Context(), "INSERT INTO templates(id,name,kind,body) VALUES(?,?,?,?)", t.ID, t.Name, t.Kind, t.Body)
		} else {
			result, err = s.DB.ExecContext(r.Context(), "UPDATE templates SET name=?,body=? WHERE id=? AND kind=?", t.Name, t.Body, t.ID, t.Kind)
		}
		if err != nil {
			httpx.Fail(w, 500, "Не удалось сохранить шаблон")
			return
		}
		if n, _ := result.RowsAffected(); n == 0 {
			httpx.Fail(w, 404, "Конфиг больше не существует")
			return
		}
		httpx.Write(w, 200, t)
	})
	r.Delete("/templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		ctx, id := r.Context(), chi.URLParam(r, "id")
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			httpx.Fail(w, 500, "Не удалось открыть библиотеку")
			return
		}
		defer tx.Rollback()
		result, err := tx.ExecContext(ctx, "DELETE FROM templates WHERE id=? AND kind='client'", id)
		if err != nil {
			httpx.Fail(w, 500, "Не удалось удалить конфиг")
			return
		}
		if n, _ := result.RowsAffected(); n == 0 {
			httpx.Fail(w, 404, "Пользовательский конфиг не найден")
			return
		}
		_, err = tx.ExecContext(ctx, `UPDATE template_order
			SET body=(SELECT json_group_array(value ORDER BY key) FROM json_each(template_order.body) WHERE value<>?)
			WHERE kind='client' AND EXISTS (SELECT 1 FROM json_each(template_order.body) WHERE value=?)`, id, id)
		if err != nil || tx.Commit() != nil {
			httpx.Fail(w, 500, "Не удалось обновить библиотеку")
			return
		}
		httpx.Write(w, 200, map[string]bool{"ok": true})
	})
	r.Post("/render", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Kind   string `json:"kind"`
			Body   string `json:"body"`
			UserID string `json:"user_id"`
		}
		if !httpx.Read(w, r, &body) {
			return
		}
		users, err := s.Users(r.Context())
		if err != nil {
			httpx.Fail(w, 500, "Не удалось прочитать пользователей")
			return
		}
		var selected *config.User
		for i := range users {
			if users[i].ID == body.UserID {
				selected = &users[i]
				break
			}
		}
		_, variables, err := assignment.Variables(r.Context(), s)
		if err != nil {
			httpx.Fail(w, 500, "Не удалось загрузить переменные")
			return
		}
		out, err := config.RenderWithVariables(body.Body, body.Kind, users, selected, variables)
		if err != nil {
			httpx.Fail(w, 400, err.Error())
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(out)
	})
}
