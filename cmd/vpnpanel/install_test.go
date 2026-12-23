package main

import "testing"

func TestValidateListeners(t *testing.T) {
	for _, tc := range []struct {
		backend, api string
		valid        bool
	}{
		{"[::1]:8090", "127.0.0.2:10085", true},
		{"127.0.0.1:8090", "", true},
		{"", "", false},
		{"127.0.0.1:0", "", false},
		{"127.0.0.1:8090", "0.0.0.0:10085", false},
		{"127.0.0.1:8090", "127.0.0.1:8090", false},
	} {
		if err := validateListeners(tc.backend, tc.api); (err == nil) != tc.valid {
			t.Errorf("%+v: %v", tc, err)
		}
	}
}

func TestValidPublicURL(t *testing.T) {
	for address, want := range map[string]bool{
		"https://example.com:443/panel":    true,
		"https://[2001:db8::1]:8090/panel": true,
		"https://192.0.2.1:8090/panel":     true,
		"https://999.1.1.1:443/panel":      false,
		"https://bad..host:443/panel":      false,
		"https://[bad]:443/panel":          false,
		"https://example.com:65536/panel":  false,
		"https://example.com:443/other":    false,
	} {
		if validPublicURL(address, "/panel") != want {
			t.Errorf("unexpected result for %q", address)
		}
	}
}
