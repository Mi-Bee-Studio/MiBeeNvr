package config

import (
	"net"
	"testing"
)

func TestListenAddr(t *testing.T) {
	t.Run("all interfaces when host unset", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_HOST", "")
		if got := ListenAddr(8554); got != ":8554" {
			t.Fatalf("expected :8554, got %q", got)
		}
	})
	t.Run("ipv4 host", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_HOST", "0.0.0.0")
		if got := ListenAddr(2121); got != "0.0.0.0:2121" {
			t.Fatalf("expected 0.0.0.0:2121, got %q", got)
		}
	})
	t.Run("ipv6 host is bracketed", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_HOST", "::")
		if got := ListenAddr(9090); got != "[::]:9090" {
			t.Fatalf("expected [::]:9090, got %q", got)
		}
	})
}

func TestApplyListenHost(t *testing.T) {
	t.Run("unset keeps addr", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_HOST", "")
		if got := ApplyListenHost(":9090"); got != ":9090" {
			t.Fatalf("expected :9090, got %q", got)
		}
	})
	t.Run("host replaces wildcard and port-only", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_HOST", "0.0.0.0")
		for _, tc := range []struct{ in, want string }{
			{":9090", "0.0.0.0:9090"},
			{"[::]:9090", "0.0.0.0:9090"},
			{"127.0.0.1:9090", "0.0.0.0:9090"},
			{"9090", "0.0.0.0:9090"},
		} {
			if got := ApplyListenHost(tc.in); got != tc.want {
				t.Fatalf("ApplyListenHost(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	})
}

func TestListenNetwork(t *testing.T) {
	cases := []struct {
		addr string
		want string
	}{
		{"0.0.0.0:9090", "tcp4"},
		{"127.0.0.1:9090", "tcp4"},
		{"[::]:9090", "tcp"},
		{"[::1]:9090", "tcp"},
		{":9090", "tcp"},
		{"example.com:9090", "tcp"},
		{"not-an-addr", "tcp"},
	}
	for _, tc := range cases {
		t.Run(tc.addr, func(t *testing.T) {
			if got := ListenNetwork(tc.addr); got != tc.want {
				t.Fatalf("ListenNetwork(%q) = %q, want %q", tc.addr, got, tc.want)
			}
		})
	}
}

// A literal IPv4 wildcard must produce an AF_INET socket: net.Listen("tcp",
// "0.0.0.0:9090") silently upgrades to the dual-stack [::] wildcard on Linux,
// which is exactly the public-IPv6 exposure fnOS store review rejected.
func TestListenNetworkBindsIPv4Wildcard(t *testing.T) {
	ln, err := net.Listen(ListenNetwork("0.0.0.0:0"), "0.0.0.0:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || addr.IP.To4() == nil {
		t.Fatalf("expected an IPv4 wildcard listener, got %s", ln.Addr())
	}
}
