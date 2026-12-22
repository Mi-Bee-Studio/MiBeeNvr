package config

import "testing"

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
