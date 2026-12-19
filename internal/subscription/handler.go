package subscription

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"vpnpanel/internal/config"
	"vpnpanel/internal/validation"
)

func (sub *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	sub.mu.Lock()
	settings := sub.settings
	sub.mu.Unlock()
	id, ok := strings.CutPrefix(r.URL.Path, settings.Path+"/")
	// Previously issued links may contain UUIDs or custom path segments.
	if !settings.Enabled || !ok || !validation.PathSegment.MatchString(id) || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	var user config.User
	err := sub.store.DB.QueryRowContext(r.Context(), "SELECT id,name,uuid,limited_uuid,enabled,expires_at FROM users WHERE sub_id=?", id).Scan(&user.ID, &user.Name, &user.UUID, &user.LimitedUUID, &user.Enabled, &user.ExpiresAt)
	if err != nil || !user.Active(time.Now()) {
		http.NotFound(w, r)
		return
	}
	templates, err := sub.store.Templates(r.Context())
	if err != nil {
		http.Error(w, "Subscription unavailable", http.StatusServiceUnavailable)
		return
	}
	configs := []json.RawMessage{}
	seen := map[string]bool{}
	for _, template := range templates {
		if template.Kind != "client" {
			continue
		}
		rendered, err := config.RenderClient(template.Body, user)
		if err == nil && !seen[string(rendered)] {
			configs = append(configs, rendered)
			seen[string(rendered)] = true
		}
	}
	headers := w.Header()
	headers.Set("Content-Type", "application/json; charset=utf-8")
	headers.Set("Cache-Control", "private, no-store")
	if settings.Title != "" {
		headers.Set("profile-title", "base64:"+base64.StdEncoding.EncodeToString([]byte(settings.Title)))
	}
	if settings.Description != "" {
		headers.Set("announce", "base64:"+base64.StdEncoding.EncodeToString([]byte(settings.Description)))
	}
	if settings.Support != "" {
		headers.Set("support-url", settings.Support)
	}
	if settings.Website != "" {
		headers.Set("profile-web-page-url", settings.Website)
	}
	if settings.Interval > 0 {
		headers.Set("profile-update-interval", strconv.Itoa(settings.Interval))
	}
	if r.Method == http.MethodGet {
		if err := recordSubscription(sub.store, r, user.ID); err != nil {
			http.Error(w, "Не удалось сохранить обращение к подписке", http.StatusServiceUnavailable)
			return
		}
		_ = json.NewEncoder(w).Encode(configs)
	}
}
