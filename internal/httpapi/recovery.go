package httpapi

import (
	"io"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"vpnpanel/internal/cluster"
	"vpnpanel/internal/httpx"
)

func mountRecovery(r chi.Router, d Dependencies) {
	s := d.Store
	r.Get("/recovery", func(w http.ResponseWriter, req *http.Request) {
		st, err := cluster.Load(s.DB)
		if err != nil {
			httpx.Fail(w, 500, "Ошибка чтения ключей")
			return
		}
		archives, err := cluster.Archives(s.DB)
		if err != nil {
			httpx.Fail(w, 500, "Ошибка чтения архивов")
			return
		}
		key := ""
		if n := len(st.Protection.Owners); n > 0 {
			key = st.Protection.Owners[n-1].Fingerprint()
		}
		var copies, total int
		var issue string
		if st.Role == "leader" && key != "" {
			_ = s.DB.QueryRow("SELECT count(*),count(CASE WHEN json_extract(metrics,'$.archive')=(SELECT archive FROM archive_source) THEN 1 END) FROM panel_nodes LEFT JOIN node_sync USING(id)").Scan(&total, &copies)
			_ = s.DB.QueryRow("SELECT issue FROM archive_status").Scan(&issue)
		}
		httpx.Write(w, 200, map[string]any{"archives": archives, "copies": copies, "total": total, "issue": issue, "fingerprint": key, "hours": cluster.Interval().Hours(), "generation": st.Protection.Reset.Epoch})
	})
	r.Get("/recovery/target", func(w http.ResponseWriter, req *http.Request) {
		target, err := cluster.RecoveryTarget(s)
		if err != nil {
			httpx.Fail(w, 409, "Ключ восстановления не настроен")
			return
		}
		w.Header().Set("Content-Disposition", "attachment; filename=target.json")
		httpx.Write(w, 200, target)
	})
	r.Get("/recovery/files/{id}", func(w http.ResponseWriter, req *http.Request) {
		var raw []byte
		var at int64
		err := s.DB.QueryRowContext(req.Context(), "SELECT body,received FROM archives WHERE id=?", chi.URLParam(req, "id")).Scan(&raw, &at)
		if err != nil {
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Disposition", "attachment; filename=panel-"+time.Unix(at, 0).UTC().Format("20060102-150405")+".vpn")
		_, _ = w.Write(raw)
	})
	r.Post("/recovery/key", func(w http.ResponseWriter, req *http.Request) {
		var owner cluster.Owner
		if !httpx.Read(w, req, &owner) {
			return
		}
		if err := cluster.Configure(s, owner); err != nil {
			httpx.Fail(w, 409, err.Error())
			return
		}
		httpx.Write(w, 200, map[string]bool{"ok": true})
	})
	r.Post("/recovery/pin", func(w http.ResponseWriter, req *http.Request) {
		var pin cluster.Pin
		if !httpx.Read(w, req, &pin) {
			return
		}
		if err := cluster.PinArchive(s, pin); err != nil {
			httpx.Fail(w, 409, err.Error())
			return
		}
		httpx.Write(w, 200, map[string]bool{"ok": true})
	})
	r.Post("/recovery/restore", func(w http.ResponseWriter, req *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, req.Body, cluster.Limit))
		if err != nil {
			httpx.Fail(w, 413, "Пакет превышает 8 МиБ")
			return
		}
		if err = cluster.Restore(req.Context(), s, raw); err != nil {
			httpx.Fail(w, 409, "Пакет отклонён. Проверьте получателя, ключ и поколение.")
			return
		}
		warning := ""
		if err = d.Subscriptions.Reload(req.Context()); err != nil {
			warning = "Управление восстановлено. Проверьте слушатель подписок: " + err.Error()
		}
		httpx.Write(w, 200, map[string]string{"warning": warning})
	})
}
