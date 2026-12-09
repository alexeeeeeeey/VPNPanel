package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

func decodeActivity(raw []byte) (map[string]any, error) {
	var data map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err := decoder.Decode(&data); err != nil {
		return nil, err
	}
	if data == nil {
		return nil, fmt.Errorf("activity counters cannot be deleted")
	}
	return data, nil
}
func activityNumber(data map[string]any, key string) (int64, error) {
	value, ok := data[key].(json.Number)
	if !ok {
		return 0, fmt.Errorf("invalid activity counter %s", key)
	}
	number, err := value.Int64()
	if err != nil || number < 0 {
		return 0, fmt.Errorf("negative or invalid activity counter %s", key)
	}
	return number, nil
}

func mergeActivityState(old, incoming Change) (Change, error) {
	next, keys, err := validateActivity(incoming)
	if err != nil {
		return old, err
	}
	if string(old.Data) == "null" {
		return incoming, nil
	}
	previous, err := decodeActivity(old.Data)
	if err != nil {
		return old, err
	}
	nextSeen, err := activityNumber(next, "last_seen_at")
	if err != nil {
		return old, err
	}
	oldSeen, err := activityNumber(previous, "last_seen_at")
	if err != nil {
		return old, err
	}
	result := next
	if oldSeen > nextSeen || (oldSeen == nextSeen && old.Version > incoming.Version) {
		result = previous
	}
	for _, key := range keys {
		a, err := activityNumber(previous, key)
		if err != nil {
			return old, err
		}
		b, err := activityNumber(next, key)
		if err != nil {
			return old, err
		}
		value := max(a, b)
		if key == "first_seen_at" {
			value = min(a, b)
		}
		result[key] = json.Number(fmt.Sprint(value))
	}
	incoming.Version = max(incoming.Version, old.Version)
	incoming.Origin = max(incoming.Origin, old.Origin)
	incoming.Data, err = json.Marshal(result)
	return incoming, err
}

func validateActivity(change Change) (map[string]any, []string, error) {
	incoming, err := decodeActivity(change.Data)
	if err != nil {
		return nil, nil, err
	}
	node, _ := incoming["node_id"].(string)
	user, _ := incoming["user_id"].(string)
	if len(node) != 36 || user == "" || incoming["id"] != change.Key {
		return nil, nil, fmt.Errorf("invalid activity identity")
	}
	keys := []string{"last_seen_at"}
	switch change.Table {
	case "xray_usage":
		period, _ := incoming["period"].(string)
		if len(period) != 7 || activityID(node, user, period) != change.Key {
			return nil, nil, fmt.Errorf("invalid usage period")
		}
		keys = append(keys, "main_up", "main_down", "limited_up", "limited_down", "sampled_at")
	case "xray_ips":
		ip, _ := incoming["ip"].(string)
		credential, _ := incoming["credential"].(string)
		if activityID(node, user, credential, ip) != change.Key {
			return nil, nil, fmt.Errorf("invalid IP record")
		}
	case "subscription_devices":
		hwid, _ := incoming["hwid"].(string)
		ua, _ := incoming["user_agent"].(string)
		identifier := hwid
		if identifier == "" {
			identifier = "no-hwid:" + ua
		}
		if activityID(node, user, identifier) != change.Key {
			return nil, nil, fmt.Errorf("invalid subscription record")
		}
		keys = append(keys, "first_seen_at", "request_count")
	}
	for _, key := range keys {
		if _, err := activityNumber(incoming, key); err != nil {
			return nil, nil, err
		}
	}
	return incoming, keys, nil
}

func mergeActivity(ctx context.Context, tx *sql.Tx, change Change) (Change, error) {
	var oldRaw string
	old := Change{}
	err := tx.QueryRowContext(ctx, "SELECT body,version,origin FROM replication_changes WHERE kind=? AND owner='' AND record_key=?", change.Table, change.Key).Scan(&oldRaw, &old.Version, &old.Origin)
	if errors.Is(err, sql.ErrNoRows) {
		oldRaw = "null"
	} else if err != nil {
		return change, err
	}
	old.Data = json.RawMessage(oldRaw)
	return mergeActivityState(old, change)
}
