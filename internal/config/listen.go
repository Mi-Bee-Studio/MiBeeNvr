package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// ListenHost returns the bind host applied to TCP listeners when
// NVR_LISTEN_HOST is set. The fnOS package sets it to 0.0.0.0 unless the user
// opts into public IPv6 in the install wizard; empty keeps the historical
// all-interfaces bind.
func ListenHost() string {
	return strings.TrimSpace(os.Getenv("NVR_LISTEN_HOST"))
}

// ListenAddr formats a listener address for port, honoring ListenHost:
// ":9090" by default, "0.0.0.0:9090" with NVR_LISTEN_HOST=0.0.0.0.
func ListenAddr(port int) string {
	host := ListenHost()
	if host == "" {
		return fmt.Sprintf(":%d", port)
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// ApplyListenHost rewrites addr's host to ListenHost when set. Used at config
// load AND on the runtime listen-address hot swap: the settings API sends
// ":<port>" for a port change, which would otherwise drop the pinned host and
// re-open the dual-stack wildcard.
func ApplyListenHost(addr string) string {
	host := ListenHost()
	if host == "" {
		return addr
	}
	if _, port, err := net.SplitHostPort(addr); err == nil {
		return net.JoinHostPort(host, port)
	}
	return net.JoinHostPort(host, strings.TrimPrefix(addr, ":"))
}

// ListenNetwork returns the Go network for addr: "tcp4" when addr carries an
// IPv4 literal host (including 0.0.0.0), otherwise "tcp".
//
// net.Listen("tcp", "0.0.0.0:9090") does NOT produce an IPv4-only socket on
// Linux: Go turns the wildcard into a dual-stack [::] listener, which is
// exactly the public-IPv6 exposure the fnOS store review flagged. "tcp4"
// keeps it AF_INET. IPv6 and empty hosts stay on "tcp" so an explicit opt-in
// ([::]) remains dual-stack rather than IPv6-only.
func ListenNetwork(addr string) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return "tcp"
	}
	ip := net.ParseIP(host)
	if ip != nil && ip.To4() != nil && !strings.Contains(host, ":") {
		return "tcp4"
	}
	return "tcp"
}
