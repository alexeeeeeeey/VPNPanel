package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"vpnpanel/internal/cluster"
	"vpnpanel/internal/httpx"
	"vpnpanel/internal/store"
)

func controlAccess(s *store.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			remote := cluster.IsRemote(r)
			write := r.Method != "GET" && r.Method != "HEAD"
			// Start the budget before waiting for in-flight polls to release Control.
			if r.Method == http.MethodPost && strings.HasPrefix(path, "/api/nodes/") && strings.HasSuffix(path, "/promote") {
				deadline := time.Now().Add(50 * time.Second)
				err := http.NewResponseController(w).SetWriteDeadline(deadline.Add(5 * time.Second))
				if err != nil && !errors.Is(err, http.ErrNotSupported) {
					httpx.Fail(w, http.StatusInternalServerError, "Не удалось задать срок ответа")
					return
				}
				ctx, cancel := context.WithDeadline(r.Context(), deadline)
				defer cancel()
				r = r.WithContext(ctx)
			}
			if path == "/api/control" || write && (path == "/api/update" || strings.HasPrefix(path, "/api/nodes")) {
				s.Control.Lock()
				defer s.Control.Unlock()
			} else {
				s.Control.RLock()
				defer s.Control.RUnlock()
			}
			st, err := cluster.Load(s.DB)
			if err != nil {
				httpx.Fail(w, 500, "Ошибка чтения роли")
				return
			}
			if path == "/api/update" && (remote || st.Role != "leader") {
				httpx.Fail(w, 403, "Обновления доступны только на головной панели")
				return
			}
			if remote {
				if path != "/api/control" {
					self, err := s.Identity()
					if err != nil || !st.Authorized(r, self.ID) || write && !cluster.Remember(s.DB, r) {
						httpx.Fail(w, 403, "Нужна подпись головного узла")
						return
					}
				}
			} else {
				if path == "/api/control" || !st.Writable() && (write || strings.HasPrefix(path, "/api/nodes/")) {
					httpx.Fail(w, 403, "Управление доступно только на головном узле")
					return
				}
				if write {
					defer s.Notify()
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
func mountControl(r chi.Router, d Dependencies) {
	r.Post("/control", func(w http.ResponseWriter, req *http.Request) {
		out, err := cluster.Receive(req, d.Store, d.Subscriptions)
		if err != nil {
			httpx.Fail(w, 409, err.Error())
			return
		}
		d.Updater.Follow(d.Context, out.UpdateTo)
		metrics := d.Sample()
		delete(metrics, "history")
		metrics["runtime"] = d.Runtime.Status()
		metrics["archive"] = out.LatestArchive
		out.Metrics, _ = json.Marshal(metrics)
		httpx.Write(w, 200, out)
	})
	r.Post("/nodes/{id}/promote", func(w http.ResponseWriter, req *http.Request) {
		if err := cluster.Transfer(req.Context(), d.Store, chi.URLParam(req, "id"), d.BasePath); err != nil {
			if errors.Is(req.Context().Err(), context.DeadlineExceeded) {
				httpx.Fail(w, http.StatusGatewayTimeout, "Истекло время подготовки передачи управления")
				return
			}
			httpx.Fail(w, 409, err.Error())
			return
		}
		httpx.Write(w, 202, map[string]string{"role": "transferring"})
	})
}
