package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"vpnpanel/internal/cluster"

	"vpnpanel/internal/httpx"
	"vpnpanel/internal/store"
)

func mountReplication(r chi.Router, s *store.Store) {
	r.Post("/sync", func(w http.ResponseWriter, req *http.Request) {
		exchangeReplication(w, req, s)
	})
}

func exchangeReplication(w http.ResponseWriter, r *http.Request, s *store.Store) {
	var request store.ReplicationRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, store.ReplicationWireLimit))
	if err := decoder.Decode(&request); err != nil || decoder.Decode(new(any)) != io.EOF {
		httpx.Fail(w, 400, "Некорректный пакет репликации")
		return
	}
	if err := s.ApplyReplication(r.Context(), request.Page); err != nil {
		if errors.Is(err, store.ErrSnapshotAhead) {
			httpx.Fail(w, http.StatusPreconditionFailed, err.Error())
			return
		}
		httpx.Fail(w, 409, err.Error())
		return
	}
	if sender := request.Sender; sender != nil {
		peer := cluster.Peer{ID: sender.ID, Name: sender.Name, URL: sender.URL, Key: sender.Key}
		if address, err := peer.Validate(); err == nil && address.Scheme == "https" &&
			len(peer.ID) == 36 && peer.Name != "" && len(peer.Name) <= 120 {
			if err := s.LearnReplicationContact(r.Context(), *sender); err != nil {
				httpx.Fail(w, 500, err.Error())
				return
			}
		}
	}
	have, err := s.ReplicationVector(r.Context())
	if err != nil {
		httpx.Fail(w, 500, err.Error())
		return
	}
	page, err := s.ReplicationChanges(r.Context(), request.Have)
	if err != nil {
		httpx.Fail(w, 500, err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(store.ReplicationRequest{Have: have, Page: page})
}
