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
