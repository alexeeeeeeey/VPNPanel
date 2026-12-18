package httpapi

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"vpnpanel/internal/httpx"
	"vpnpanel/internal/store"
)

func mountActivity(r chi.Router, s *store.Store) {
	r.Get("/traffic", func(w http.ResponseWriter, req *http.Request) {
		q := req.URL.Query()
		period := q.Get("period")
		switch period {
		case "":
			period = "30d"
		case "24h", "7d", "30d", "31d", "365d":
		default:
			httpx.Fail(w, 400, "Неизвестный период статистики")
			return
		}
		series, err := s.Traffic(req.Context(), time.Now(), period, q.Get("node"), q.Get("user"))
		if err != nil {
			httpx.Fail(w, 500, "Не удалось загрузить историю трафика")
			return
		}
		httpx.Write(w, 200, series)
	})
	r.Get("/users/{id}/activity", func(w http.ResponseWriter, req *http.Request) {
		id := chi.URLParam(req, "id")
		var exists bool
		if err := s.DB.QueryRowContext(req.Context(), "SELECT EXISTS(SELECT 1 FROM users WHERE id=?)", id).Scan(&exists); err != nil {
			httpx.Fail(w, 500, "Не удалось загрузить пользователя")
			return
		}
		if !exists {
			httpx.Fail(w, 404, "Пользователь не найден")
			return
		}
		result, err := s.UserActivity(req.Context(), id)
		if err != nil {
			httpx.Fail(w, 500, "Не удалось прочитать статистику")
			return
		}
		result.Period = store.BillingPeriod(time.Now())
		httpx.Write(w, 200, result)
	})
}
