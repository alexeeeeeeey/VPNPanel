package main

import (
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

func validateListeners(backend, api string) error {
	if api == backend {
		return fmt.Errorf("backend и API Xray требуют разные адреса")
	}
	for i, value := range []string{backend, api} {
		if i == 1 && value == "" {
			continue
		}
		addr, err := netip.ParseAddrPort(value)
		if err != nil || !addr.Addr().IsLoopback() || addr.Addr().Zone() != "" || addr.Port() == 0 {
			return fmt.Errorf("нужен loopback IP с портом от 1 до 65535: %q", value)
		}
	}
	return nil
}

var dnsLabel = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)

func validHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.Zone() == ""
	}
	if len(host) > 253 || strings.Trim(host, "0123456789.") == "" {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func validPublicURL(address, prefix string) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || !validHost(u.Hostname()) {
		return false
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	return err == nil && port > 0 && address == "https://"+net.JoinHostPort(u.Hostname(), u.Port())+prefix
}

func checkInstall(publicURL, prefix, backend, api string) error {
	if !validPublicURL(publicURL, prefix) {
		return fmt.Errorf("некорректный адрес панели %q", publicURL)
	}
	for _, addr := range []string{backend, api} {
		if addr == "" {
			continue
		}
		l, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("не удалось занять %s: %w", addr, err)
		}
		defer l.Close()
	}
	return nil
}
