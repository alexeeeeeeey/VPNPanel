package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"vpnpanel/internal/httpx"
)

func mountUpdates(r chi.Router, d Dependencies) {
	r.Get("/update-status", func(w http.ResponseWriter, req *http.Request) {
		httpx.Write(w, http.StatusOK, d.Updater.Status())
	})

	r.Get("/update", func(w http.ResponseWriter, req *http.Request) {
		state, err := d.Updater.Check(req.Context())
		if err != nil {
			httpx.Fail(w, http.StatusBadGateway, err.Error())
			return
		}
		httpx.Write(w, http.StatusOK, state)
	})
	r.Post("/update", func(w http.ResponseWriter, req *http.Request) {
		var input struct {
			Version string `json:"version"`
		}
		if !httpx.Read(w, req, &input) {
			return
		}
		current := d.Updater.Status().Current
		err := d.Updater.Start(d.Context, input.Version, func() error {
			// Keep the running version's queue intact if the leader fails to upgrade.
			tx, err := d.Store.DB.BeginTx(req.Context(), nil)
			if err != nil {
				return err
			}
			defer tx.Rollback()
			if _, err := tx.Exec("DELETE FROM node_updates WHERE version<>?", current); err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT OR IGNORE INTO node_updates(id,version) SELECT id,? FROM panel_nodes", input.Version); err != nil {
				return err
			}
			return tx.Commit()
		})
		if err != nil {
			httpx.Fail(w, http.StatusConflict, err.Error())
			return
		}
		httpx.Write(w, http.StatusAccepted, d.Updater.Status())
	})
}
