package access

import (
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"os"
	"strings"
)

func mtlsProxyKey() (string, error) {
	key := os.Getenv("VPNPANEL_MTLS_PROXY_KEY")
	if path := os.Getenv("VPNPANEL_MTLS_PROXY_KEY_FILE"); path != "" {
		if key != "" {
			return "", errors.New("set only one mTLS proxy key source")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return "", errors.New("cannot read mTLS proxy key file")
		}
		key = strings.TrimSpace(string(raw))
	}
	if key != "" {
		raw, err := hex.DecodeString(key)
		if err != nil || len(raw) != 32 {
			return "", errors.New("mTLS proxy key must contain 64 hexadecimal characters")
		}
	}
	return key, nil
}

type certificateAccess struct{ key string }

func loopbackRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(host).IsLoopback()
}

func (a certificateAccess) trustedProxy(r *http.Request) bool {
	return a.key != "" && loopbackRequest(r) && len(r.Header.Values("X-Panel-Proxy-Key")) == 1 && secretEqual(r.Header.Get("X-Panel-Proxy-Key"), a.key)
}

func (a certificateAccess) authorize(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	trusted := a.trustedProxy(r)
	verified := trusted && r.Header.Get("X-Panel-Client-Verify") == "SUCCESS" && r.Header.Get("X-Forwarded-Proto") == "https"
	// A local SSH CLI proves possession of the same node-local proxy secret.
	// nginx always clears this header, so it cannot bypass certificate checks.
	cli := trusted && r.Header.Get("X-Panel-CLI") == "1" && strings.HasPrefix(r.URL.Path, "/api/")
	if !verified && !cli {
		http.NotFound(w, r)
		return false
	}
	return true
}
