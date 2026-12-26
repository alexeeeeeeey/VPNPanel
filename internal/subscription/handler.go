package subscription

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"vpnpanel/internal/config"
	"vpnpanel/internal/store"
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
	var upload, download int64
	now := time.Now()
	err := sub.store.DB.QueryRowContext(r.Context(), `SELECT u.id,u.uuid,u.limited_uuid,u.enabled,u.expires_at,u.limited_bytes,
 max(0,coalesce(sum(x.limited_up),0)+coalesce(e.upload,0)-coalesce(b.upload,0)),
 max(0,coalesce(sum(x.limited_down),0)+coalesce(e.total-e.upload,0)-coalesce(b.download,0))
 FROM users u
 LEFT JOIN xray_usage x ON x.user_id=u.id AND x.period=?1
 LEFT JOIN limited_resets b ON b.user_id=u.id AND b.period=?1
 LEFT JOIN external_usage e ON e.user_id=u.id AND e.period=?1
 WHERE u.sub_id=?2 GROUP BY u.id`, store.BillingPeriod(now), id).Scan(
		&user.ID, &user.UUID, &user.LimitedUUID, &user.Enabled, &user.ExpiresAt, &user.LimitedBytes, &upload, &download)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		http.Error(w, "Subscription unavailable", http.StatusServiceUnavailable)
		return
	}
	if !user.Active(now) {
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
	if r.Method == http.MethodGet {
		if err := recordSubscription(sub.store, r, user.ID); err != nil {
			http.Error(w, "Не удалось сохранить обращение к подписке", http.StatusServiceUnavailable)
			return
		}
	}
	headers := w.Header()
	headers.Set("Subscription-Userinfo", fmt.Sprintf("upload=%d; download=%d; total=%d; expire=%d",
		upload, download, user.LimitedBytes, user.ExpiresAt))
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
		_ = json.NewEncoder(w).Encode(configs)
	}
}
