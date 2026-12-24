package xray

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"reflect"
	"slices"
	"time"

	"vpnpanel/internal/config"
)

// A removal or a credential change needs a restart to close existing sessions.
func addedUsers(previous, next []byte, address string) ([]byte, int, bool) {
	old, err := config.Decode(string(previous))
	if err != nil {
		return nil, 0, false
	}
	current, err := config.Decode(string(next))
	if err != nil {
		return nil, 0, false
	}
	before, _ := old["inbounds"].([]any)
	after, _ := current["inbounds"].([]any)
	if len(before) == 0 || len(before) != len(after) {
		return nil, 0, false
	}
	var changes []any
	count := 0
	for i, item := range after {
		if reflect.DeepEqual(before[i], item) {
			continue
		}
		a, _ := before[i].(map[string]any)
		b, _ := item.(map[string]any)
		tag, _ := b["tag"].(string)
		if tag == "" || b["protocol"] != "vless" {
			return nil, 0, false
		}
		left, _ := a["settings"].(map[string]any)
		right, _ := b["settings"].(map[string]any)
		existing, ok := left["clients"].([]any)
		if !ok {
			return nil, 0, false
		}
		clients, ok := right["clients"].([]any)
		if !ok {
			return nil, 0, false
		}
		additions, ok := clientAdditions(existing, clients)
		if !ok {
			return nil, 0, false
		}
		delete(left, "clients")
		delete(right, "clients")
		if !reflect.DeepEqual(a, b) {
			return nil, 0, false
		}
		if len(additions) > 0 {
			right["clients"] = additions
			changes = append(changes, b)
			count += len(additions)
		}
	}
	delete(old, "inbounds")
	delete(current, "inbounds")
	if !reflect.DeepEqual(old, current) {
		return nil, 0, false
	}
	if count == 0 {
		return nil, 0, true
	}
	api, _ := current["api"].(map[string]any)
	services, _ := api["services"].([]any)
	if address == "" || api["listen"] != address || !slices.Contains(services, any("HandlerService")) {
		return nil, 0, false
	}
	payload, err := json.Marshal(map[string]any{"inbounds": changes})
	return payload, count, err == nil
}

func clientAdditions(existing, clients []any) ([]any, bool) {
	pending := make(map[string]any, len(existing))
	for _, client := range existing {
		fields, _ := client.(map[string]any)
		id, _ := fields["id"].(string)
		if id == "" || pending[id] != nil {
			return nil, false
		}
		pending[id] = client
	}
	var additions []any
	for _, client := range clients {
		fields, _ := client.(map[string]any)
		id, _ := fields["id"].(string)
		if id == "" {
			return nil, false
		}
		if prior, found := pending[id]; found {
			if !reflect.DeepEqual(prior, client) {
				return nil, false
			}
			delete(pending, id)
		} else {
			additions = append(additions, client)
		}
	}
	return additions, len(pending) == 0
}

func applyUsers(ctx context.Context, binary, address string, previous, next []byte) bool {
	payload, count, ok := addedUsers(previous, next, address)
	if !ok || count == 0 {
		return ok
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "api", "adu", "--server="+address, "stdin:")
	cmd.Stdin = bytes.NewReader(payload)
	output, err := cmd.Output()
	// adu can exit successfully after applying only part of the batch.
	return err == nil && bytes.HasSuffix(bytes.TrimSpace(output), []byte(fmt.Sprintf("Added %d user(s) in total.", count)))
}
