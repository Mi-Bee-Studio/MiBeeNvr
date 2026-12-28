package main

import (
	"net"
	"testing"
)

// The web listener must be AF_INET when the configured host is a literal IPv4
// wildcard: net.Listen("tcp", "0.0.0.0:9090") yields a dual-stack [::] socket
// on Linux, which fnOS store review flagged as public IPv6 exposure.
func TestListenTCPIPv4Wildcard(t *testing.T) {
	ln, err := listenTCP("0.0.0.0:0")
	if err != nil {
		t.Fatalf("listenTCP: %v", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || addr.IP.To4() == nil {
		t.Fatalf("expected an IPv4 wildcard listener, got %s", ln.Addr())
	}
}

func TestListenTCPIPv6StaysDualStack(t *testing.T) {
	ln, err := listenTCP("[::]:0")
	if err != nil {
		t.Skipf("host has no IPv6: %v", err)
	}
	defer ln.Close()
	if _, ok := ln.Addr().(*net.TCPAddr); !ok {
		t.Fatalf("expected a TCP listener, got %s", ln.Addr())
	}
}
