package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
)

type User struct {
	ID                     string `json:"id"`
	Name                   string `json:"name"`
	UUID                   string `json:"uuid"`
	LimitedUUID            string `json:"limited_uuid"`
	SubID                  string `json:"sub_id"`
	ExpiresAt              int64  `json:"expires_at"`
	CreatedAt              int64  `json:"created_at"`
	LimitedBytes           int64  `json:"limited_bytes"`
	Enabled                bool   `json:"enabled"`
	TotalMain              int64  `json:"total_main"`
	TotalLimited           int64  `json:"total_limited"`
	QuotaLimited           int64  `json:"quota_limited"`
	LimitedUsedBytes       *int64 `json:"limited_used_bytes"`
	LastSeenAt             int64  `json:"last_seen_at"`
	SubscriptionLastSeenAt int64  `json:"subscription_last_seen_at"`
	DeviceCount            int    `json:"device_count"`
	UnknownClientCount     int    `json:"unknown_client_count"`
}

func (u User) Active(now time.Time) bool {
	return u.Enabled && (u.ExpiresAt == 0 || now.Unix() < u.ExpiresAt)
}

// Decode preserves numbers and rejects duplicate fields, trailing data and non-object configurations.
func Decode(raw string) (map[string]any, error) {
	d := json.NewDecoder(strings.NewReader(raw))
	d.UseNumber()
	decoded, err := decodeValue(d)
	if err != nil {
		return nil, fmt.Errorf("JSON: %w", err)
	}
	value, ok := decoded.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("корень конфига должен быть объектом")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("лишние данные после JSON")
	}
	return value, nil
}

func decodeValue(d *json.Decoder) (any, error) {
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch token {
	case json.Delim('{'):
		value := map[string]any{}
		for d.More() {
			keyToken, err := d.Token()
			if err != nil {
				return nil, err
			}
			key, ok := keyToken.(string)
			if !ok {
				return nil, fmt.Errorf("ожидается ключ объекта")
			}
			if _, exists := value[key]; exists {
				return nil, fmt.Errorf("повторяющийся ключ %q: поля объектов автоматически не объединяются", key)
			}
			item, err := decodeValue(d)
			if err != nil {
				return nil, err
			}
			value[key] = item
		}
		_, err := d.Token()
		return value, err
	case json.Delim('['):
		value := []any{}
		for d.More() {
			item, err := decodeValue(d)
			if err != nil {
				return nil, err
			}
			value = append(value, item)
		}
		_, err := d.Token()
		return value, err
	default:
		return token, nil
	}
}

// ValidateTemplate checks source values only on save. Preview and existing
// assignments can still render the original document.
func ValidateTemplate(raw, kind string) error {
	root, err := Decode(raw)
	if err != nil {
		return err
	}
	var fields map[string]string
	var markers map[string]any
	switch kind {
	case "server":
		fields = map[string]string{
			"listen": "INBOUND_IP", "sendThrough": "OUTBOUND_IP",
			"serverNames": "SNI_DOMAIN", "privateKey": "PRIVATE_KEY", "shortIds": "SHORT_ID",
		}
		markers = serverMarkers(nil)
	case "client":
		fields = map[string]string{
			"remarks": "PROFILE_NAME", "address": "SERVER_ADDRESS",
			"serverName": "SNI_DOMAIN", "publicKey": "PUBLIC_KEY", "shortId": "SHORT_ID",
		}
		markers = clientMarkers(User{})
	default:
		return fmt.Errorf("неизвестный тип шаблона")
	}
	if missing := unfilled(root, "", fields); missing != "" {
		return fmt.Errorf("заполните поле шаблона %s", missing)
	}
	_, err = replace(root, markers)
	return err
}

func unfilled(value any, key string, fields map[string]string) string {
	switch v := value.(type) {
	case string:
		if v != "" && v == fields[key] {
			return v
		}
	case []any:
		for _, item := range v {
			if found := unfilled(item, key, fields); found != "" {
				return found
			}
		}
	case map[string]any:
		for name, item := range v {
			if found := unfilled(item, name, fields); found != "" {
				return found
			}
		}
	}
	return ""
}

func RenderClient(raw string, user User) ([]byte, error) {
	if !user.Active(time.Now()) {
		return nil, fmt.Errorf("выберите активного пользователя")
	}
	return substituteMarkers(raw, clientMarkers(user))
}

func clientMarkers(user User) map[string]any {
	return map[string]any{"&UUID": user.UUID, "&UUID_LIMITED": user.LimitedUUID}
}

func Render(raw string, users []User) ([]byte, error) {
	return substituteMarkers(raw, serverMarkers(users))
}

func serverMarkers(users []User) map[string]any {
	now := time.Now()
	main, limited := []any{}, []any{}
	for _, u := range users {
		if !u.Active(now) {
			continue
		}
		main = append(main, map[string]any{"id": u.UUID, "email": u.ID + ".main"})
		if u.LimitedBytes == 0 || u.QuotaLimited < u.LimitedBytes {
			limited = append(limited, map[string]any{"id": u.LimitedUUID, "email": u.ID + ".limited"})
		}
	}
	return map[string]any{"&CLIENTS_MAIN": main, "&CLIENTS_LIMITED": limited}
}

func substituteMarkers(raw string, vars map[string]any) ([]byte, error) {
	root, err := Decode(raw)
	if err != nil {
		return nil, err
	}
	value, err := replace(root, vars)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	e := json.NewEncoder(&out)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	err = e.Encode(value)
	return out.Bytes(), err
}

func replace(value any, vars map[string]any) (any, error) {
	switch v := value.(type) {
	case string:
		if replacement, ok := vars[v]; ok {
			return replacement, nil
		}
		// Markers occupy a complete JSON string; URLs and arbitrary config strings stay untouched.
		if strings.HasPrefix(v, "&") {
			return nil, fmt.Errorf("неизвестная метка %q: метка должна занимать всё значение строки", v)
		}
	case []any:
		for i, item := range v {
			next, err := replace(item, vars)
			if err != nil {
				return nil, err
			}
			v[i] = next
		}
	case map[string]any:
		for key, item := range v {
			if strings.HasPrefix(key, "&") {
				return nil, fmt.Errorf("метки в ключах JSON не поддерживаются")
			}
			next, err := replace(item, vars)
			if err != nil {
				return nil, err
			}
			v[key] = next
		}
	}
	return value, nil
}
