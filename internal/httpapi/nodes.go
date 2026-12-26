package httpapi

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"vpnpanel/internal/buildinfo"
	"vpnpanel/internal/cluster"
	"vpnpanel/internal/httpx"
	"vpnpanel/internal/store"
	"vpnpanel/internal/validation"
)

func mountNodes(r chi.Router, db *sql.DB) {
	r.Get("/nodes", func(w http.ResponseWriter, req *http.Request) {
		all := map[string]cluster.Peer{}
		pending := map[string]bool{}
		rows, err := db.QueryContext(req.Context(), `SELECT p.id,p.name,p.url,u.id IS NOT NULL FROM panel_nodes p LEFT JOIN node_updates u ON p.id=u.id AND u.version=?`, buildinfo.Version)
		if err != nil {
			httpx.Fail(w, 500, "Не удалось загрузить серверы")
			return
		}
		defer rows.Close()
		for rows.Next() {
			var p cluster.Peer
			var updating bool
			if err := rows.Scan(&p.ID, &p.Name, &p.URL, &updating); err != nil {
				httpx.Fail(w, 500, "Не удалось загрузить серверы")
				return
			}
			all[p.ID] = p
			pending[p.ID] = updating
		}
		if rows.Err() != nil {
			httpx.Fail(w, 500, "Не удалось загрузить серверы")
			return
		}
		var self store.Identity
		if err := db.QueryRowContext(req.Context(), "SELECT uuid,name,url FROM node_identity WHERE singleton=1").Scan(&self.ID, &self.Name, &self.URL); err != nil {
			httpx.Fail(w, 500, "Не удалось загрузить настройки узла")
			return
		}
		nodes := []string{"local"}
		for id := range all {
			nodes = append(nodes, id)
		}
		slices.Sort(nodes[1:])
		rows.Close()
		st, err := cluster.Load(db)
		if err != nil {
			httpx.Fail(w, 500, "Ошибка роли")
			return
		}
		items := make([]map[string]any, 0, len(all))
		for _, id := range nodes[1:] {
			var checked int64
			var issue string
			var metrics string
			_ = db.QueryRow("SELECT checked,error,json_remove(metrics,'$.archive') FROM node_sync WHERE id=?", id).Scan(&checked, &issue, &metrics)
			items = append(items, map[string]any{"id": id, "name": all[id].Name, "url": all[id].URL, "managed": true, "update_pending": pending[id], "checked": checked, "sync_error": issue, "metrics": json.RawMessage(orNull(metrics))})
		}
		var code string
		if st.Role != "leader" && self.URL != "" && st.LeaderPublic() != "" {
			if u, err := url.Parse(self.URL); err == nil {
				code, _ = st.ConnectionCode(cluster.Peer{ID: self.ID, Name: self.Name, URL: self.URL}, u.Path)
			}
		}
		httpx.Write(w, 200, map[string]any{"role": st.Role, "nodes": nodes, "items": items, "self": self, "leader_public": st.LeaderPublic(), "connection": code, "error": ""})
	})
	r.Post("/nodes/local/leader", func(w http.ResponseWriter, req *http.Request) {
		var id string
		if db.QueryRow("SELECT uuid FROM node_identity").Scan(&id) != nil || cluster.InitLeader(db, id) != nil {
			httpx.Fail(w, 409, "Не удалось назначить головную панель")
			return
		}
		httpx.Write(w, 200, map[string]bool{"ok": true})
	})
	r.Post("/nodes/local/trust", func(w http.ResponseWriter, req *http.Request) {
		var in struct {
			Public string `json:"leader_public"`
		}
		if !httpx.Read(w, req, &in) {
			return
		}
		if err := cluster.TrustLeader(db, in.Public); err != nil {
			httpx.Fail(w, 400, err.Error())
			return
		}
		httpx.Write(w, 200, map[string]bool{"ok": true})
	})
	save := func(w http.ResponseWriter, req *http.Request) {
		var input struct {
			cluster.Peer
			Code string `json:"code"`
		}
		if !httpx.Read(w, req, &input) {
			return
		}
		p := input.Peer
		if chi.URLParam(req, "id") == "local" {
			p.Name = strings.TrimSpace(p.Name)
			if p.Name == "" || len(p.Name) > 120 || input.Code != "" {
				httpx.Fail(w, 400, "Укажите имя и публичный URL своего узла")
				return
			}
			if p.URL != "" {
				u, err := url.Parse(p.URL)
				if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.RawPath != "" ||
					(u.Path != "" && !validation.Path.MatchString(u.Path)) ||
					(u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
					httpx.Fail(w, 400, "Некорректный публичный URL")
					return
				}
			}
			if _, err := db.ExecContext(req.Context(), "UPDATE node_identity SET name=?,url=? WHERE singleton=1", p.Name, p.URL); err != nil {
				httpx.Fail(w, 500, "Не удалось сохранить настройки узла")
				return
			}
			httpx.Write(w, 200, map[string]bool{"ok": true})
			return
		}
		st, err := cluster.Load(db)
		if err != nil || st.Role != "leader" {
			httpx.Fail(w, 409, "Сначала назначьте головную панель")
			return
		}
		id := chi.URLParam(req, "id")
		if input.Code != "" {
			raw, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(input.Code))
			var conn cluster.Connection
			if err != nil || json.Unmarshal(raw, &conn) != nil || conn.Leader == "" {
				httpx.Fail(w, 400, "Некорректная строка подключения")
				return
			}
			if conn.Leader != st.LeaderPublic() || id != "" && id != conn.ID {
				httpx.Fail(w, 409, "Не совпадает публичный ключ головной панели или UUID узла")
				return
			}
			p = conn.Peer
		} else if id != "" {
			p.ID = id
		}
		if len(p.ID) != 36 {
			httpx.Fail(w, 400, "Укажите UUID узла")
			return
		}
		p.Name = strings.TrimSpace(p.Name)
		if p.Name == "" || len(p.Name) > 120 {
			httpx.Fail(w, 400, "Укажите имя длиной от 1 до 120 байт")
			return
		}
		target, err := p.Validate()
		if err != nil {
			httpx.Fail(w, 400, err.Error())
			return
		}
		var oldURL string
		if id != "" {
			err = db.QueryRowContext(req.Context(), "SELECT url FROM panel_nodes WHERE id=?", id).Scan(&oldURL)
			if errors.Is(err, sql.ErrNoRows) {
				httpx.Fail(w, 404, "Сервер не найден")
				return
			}
			if err != nil {
				httpx.Fail(w, 500, "Не удалось прочитать сервер")
				return
			}
		}
		if oldURL != p.URL || input.Code != "" {
			endpoint := "/node-api/status"
			probe, err := http.NewRequestWithContext(req.Context(), http.MethodGet, target.String()+endpoint, nil)
			if err != nil {
				httpx.Fail(w, 400, "Некорректный адрес узла")
				return
			}
			if st.Sign(probe, p.ID, "status") != nil {
				httpx.Fail(w, 500, "Ошибка подписи")
				return
			}
			client := &http.Client{Transport: cluster.Transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			response, err := client.Do(probe)
			if err != nil {
				httpx.Fail(w, 502, "Не удалось проверить идентичность узла")
				return
			}
			var identity struct {
				ID string `json:"node_id"`
			}
			err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&identity)
			response.Body.Close()
			if response.StatusCode == 403 {
				httpx.Fail(w, 403, "Узел не доверяет ключу этой панели")
				return
			}
			if response.StatusCode != 200 || err != nil || !validation.PathSegment.MatchString(identity.ID) || len(identity.ID) != 36 {
				httpx.Fail(w, 502, "Узел не передал свой UUID")
				return
			}
			if p.ID != identity.ID {
				httpx.Fail(w, 409, "UUID узла не совпадает со строкой подключения")
				return
			}

			var own string
			if err := db.QueryRowContext(req.Context(), "SELECT uuid FROM node_identity WHERE singleton=1").Scan(&own); err != nil {
				httpx.Fail(w, 500, "Не удалось прочитать UUID панели")
				return
			}
			if own == p.ID {
				httpx.Fail(w, 409, "Этот узел уже локальный")
				return
			}
		}
		if id == "" {
			result, err := db.ExecContext(req.Context(), "INSERT INTO panel_nodes(id,name,url) VALUES(?,?,?) ON CONFLICT(id) DO NOTHING", p.ID, p.Name, p.URL)
			if err != nil {
				httpx.Fail(w, 500, "Не удалось добавить сервер")
				return
			}
			if count, _ := result.RowsAffected(); count == 0 {
				httpx.Fail(w, 409, "Сервер с таким именем уже есть")
				return
			}
		} else {
			result, err := db.ExecContext(req.Context(), "UPDATE panel_nodes SET name=?,url=? WHERE id=?", p.Name, p.URL, id)
			if err != nil {
				httpx.Fail(w, 500, "Не удалось сохранить сервер")
				return
			}
			if count, _ := result.RowsAffected(); count == 0 {
				httpx.Fail(w, 404, "Сервер не найден")
				return
			}
		}
		httpx.Write(w, 200, map[string]string{"id": p.ID})
	}
	r.Post("/nodes", save)
	r.Put("/nodes/{id}", save)
	r.Delete("/nodes/{id}", func(w http.ResponseWriter, req *http.Request) {
		result, err := db.ExecContext(req.Context(), "DELETE FROM panel_nodes WHERE id=?", chi.URLParam(req, "id"))
		if err != nil {
			httpx.Fail(w, 500, "Не удалось удалить сервер")
			return
		}
		if count, _ := result.RowsAffected(); count == 0 {
			httpx.Fail(w, 404, "Сервер не найден")
			return
		}
		httpx.Write(w, 200, map[string]bool{"ok": true})
	})
	r.Handle("/nodes/{id}/{endpoint}", http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		id, endpoint := chi.URLParam(req, "id"), chi.URLParam(req, "endpoint")
		if !cluster.Operation(req.Method, endpoint) {
			http.NotFound(w, req)
			return
		}
		var p cluster.Peer
		err := db.QueryRowContext(req.Context(), "SELECT id,url FROM panel_nodes WHERE id=?", id).Scan(&p.ID, &p.URL)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				http.NotFound(w, req)
			} else {
				httpx.Fail(w, 500, "Не удалось прочитать сервер")
			}
			return
		}
		u, err := p.Validate()
		if err != nil {
			httpx.Fail(w, 502, "Неверные настройки узла")
			return
		}
		{
			st, err := cluster.Load(db)
			if err != nil || st.Role != "leader" || st.Sign(req, id, endpoint) != nil {
				httpx.Fail(w, 403, "Ошибка подписи")
				return
			}
		}
		proxy := &httputil.ReverseProxy{
			ModifyResponse: func(res *http.Response) error {
				res.Header = http.Header{"Content-Type": []string{"application/json"}, "X-Content-Type-Options": []string{"nosniff"}, "Cache-Control": []string{"no-store"}}
				return nil
			},
			Transport: cluster.Transport,
			Rewrite: func(r *httputil.ProxyRequest) {
				r.SetURL(u)
				r.Out.URL.Path = u.Path + "/node-api/" + endpoint
				r.Out.URL.RawPath = ""
				r.Out.URL.RawQuery = ""
				r.Out.Header = http.Header{"Content-Type": []string{"application/json"}}
				for _, k := range []string{"X-Control-Time", "X-Control-Signature", "X-Panel-Request"} {
					r.Out.Header.Set(k, r.In.Header.Get(k))
				}
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
				httpx.Fail(w, 502, "Узел недоступен")
			},
		}
		proxy.ServeHTTP(w, req)
	}))
}

func orNull(value string) string {
	if value == "" {
		return "null"
	}
	return value
}
