package httpapi

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"vpnpanel/internal/httpx"
	"vpnpanel/internal/metrics"
)

func mountProviderQuota(r chi.Router, meter *metrics.ProviderMeter) {
	r.Get("/provider-quota", func(w http.ResponseWriter, req *http.Request) {
		httpx.Write(w, 200, meter.Status())
	})
	r.Put("/provider-quota", func(w http.ResponseWriter, req *http.Request) {
		var input struct {
			Limit     *int64 `json:"limit_bytes"`
			Used      *int64 `json:"used_bytes"`
			Direction string `json:"direction"`
			Interface string `json:"interface"`
			ResetDay  int    `json:"reset_day"`
		}
		if !httpx.Read(w, req, &input) {
			return
		}
		if input.Limit == nil {
			httpx.Fail(w, 400, "Укажите лимит в байтах")
			return
		}
		status, err := meter.Configure(req.Context(), metrics.ProviderSettings{Limit: *input.Limit, Direction: input.Direction, Interface: input.Interface, ResetDay: input.ResetDay}, input.Used)
		if errors.Is(err, metrics.ErrInvalidQuota) {
			httpx.Fail(w, 400, err.Error())
			return
		}
		if err != nil {
			httpx.Fail(w, 500, "Не удалось сохранить лимит провайдера")
			return
		}
		httpx.Write(w, 200, status)
	})
}
