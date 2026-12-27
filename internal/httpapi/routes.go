package httpapi

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"vpnpanel/internal/httpx"
	"vpnpanel/internal/metrics"
	"vpnpanel/internal/store"
	"vpnpanel/internal/subscription"
	"vpnpanel/internal/update"
	"vpnpanel/internal/xray"
)

type Dependencies struct {
	Store         *store.Store
	Listen        string
	BasePath      string
	Subscriptions *subscription.Service
	Provider      *metrics.ProviderMeter
	Sample        func() map[string]any
	Updater       *update.Manager
	Context       context.Context
	Runtime       *xray.Runtime
	Collector     *xray.Collector
}

func New(deps Dependencies) *chi.Mux {
	s := deps.Store
	r := chi.NewRouter()
	r.Use(middleware.Recoverer)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// No cross-origin mutations: Vite forwards same-origin requests during development.
			if r.Method != "GET" && r.Method != "HEAD" {
				if r.Header.Get("X-Panel-Request") != "1" {
					httpx.Fail(w, 403, "Отсутствует заголовок запроса панели")
					return
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	r.Route("/api", func(r chi.Router) {
		r.Use(controlAccess(s))
		mountNodes(r, s.DB, deps.BasePath)
		r.Get("/settings", func(w http.ResponseWriter, req *http.Request) {
			httpx.Write(w, 200, map[string]string{
				"listen": deps.Listen, "base_path": deps.BasePath, "xray_api": deps.Collector.Address(),
			})
		})
		mountControl(r, deps)
		mountXrayConfig(r, s, deps.Collector.Address())
		mountActivity(r, s)
		r.Get("/status", func(w http.ResponseWriter, req *http.Request) {
			status := deps.Sample()
			status["provider_quota"] = deps.Provider.Status()
			runtime := deps.Runtime.Status()
			status["xray_state"] = runtime.State
			status["xray_error"] = runtime.Error
			status["xray_enabled"] = runtime.Enabled
			httpx.Write(w, 200, status)
		})
		mountProviderQuota(r, deps.Provider)
		r.Get("/runtime", func(w http.ResponseWriter, req *http.Request) { httpx.Write(w, 200, deps.Runtime.Status()) })
		r.Put("/runtime", func(w http.ResponseWriter, req *http.Request) {
			var input struct {
				Enabled *bool `json:"enabled"`
			}
			if !httpx.Read(w, req, &input) {
				return
			}
			if !deps.Provider.Status().Managed {
				httpx.Fail(w, 409, "Панель не управляет Xray на этом сервере")
				return
			}
			if input.Enabled == nil {
				httpx.Fail(w, 400, "Укажите enabled")
				return
			}
			if err := deps.Runtime.SetEnabled(req.Context(), *input.Enabled); err != nil {
				httpx.Fail(w, 500, "Не удалось сохранить состояние Xray")
				return
			}
			httpx.Write(w, 200, deps.Runtime.Status())
		})
		r.Get("/logs", func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			httpx.Write(w, 200, map[string]any{"entries": deps.Runtime.Logs.Entries(), "usage": deps.Collector.Status()})
		})
		r.Get("/usage-status", func(w http.ResponseWriter, req *http.Request) { httpx.Write(w, 200, deps.Collector.Status()) })
		mountUpdates(r, deps)
		mountUsers(r, s)
		mountTemplates(r, s)
		mountTemplateOrder(r, s)
		mountSubscriptions(r, deps.Subscriptions)
	})
	return r
}
