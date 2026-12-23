package cli

import (
	"errors"
	"net/netip"
	"os"
	"os/exec"
	"strings"
)

func endpoint(addr string, port int, prefix string) (string, error) {
	ip, err := netip.ParseAddr(addr)
	if err != nil || !ip.IsLoopback() || ip.Zone() != "" || port < 1 || port > 65535 || !basePath.MatchString(prefix) {
		return "", errors.New("invalid loopback IP, port or base path")
	}
	return "http://" + netip.AddrPortFrom(ip, uint16(port)).String() + prefix + "/api/", nil
}

func Execute(host, addr string, port int, prefix, authFile string, args []string) error {
	if host == "" || strings.HasPrefix(host, "-") || strings.ContainsAny(host, " \t\r\n@/") {
		return errors.New("specify a valid SSH alias and API port\n" + Usage)
	}
	base, err := endpoint(addr, port, prefix)
	if err != nil {
		return err
	}
	if !authPath.MatchString(authFile) {
		return errors.New("specify an absolute remote auth-file path without spaces or shell characters")
	}
	method, path, payload, err := request(args)
	if err != nil {
		return err
	}
	remote := "curl -q --globoff --silent --show-error --fail-with-body --max-time 20 --noproxy '*' -X " + method
	remote += " --header @" + authFile
	if payload != nil {
		remote += " -H 'Content-Type: application/json' -H 'X-Panel-Request: 1' --data-binary @-"
	}
	remote += " '" + base + path + "'"
	cmd := exec.Command("ssh", "-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8", "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2", "--", host, remote)
	cmd.Stdin = strings.NewReader(string(payload))
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
