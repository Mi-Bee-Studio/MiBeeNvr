package config

import "testing"

// TestApplyDefaults_ListenPortEnvOverride verifies NVR_LISTEN_PORT drives
// server.listen (issue #269). Env wins over both the default (:9090) and an
// explicit config-file value; an empty env leaves the config/default in place.
func TestApplyDefaults_ListenPortEnvOverride(t *testing.T) {
	t.Helper()

	// Default applies when nothing is set.
	t.Run("default_when_env_unset", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_PORT", "")
		var cfg Config
		cfg.ApplyDefaults()
		if cfg.Server.Listen != ":9090" {
			t.Fatalf("expected default :9090, got %q", cfg.Server.Listen)
		}
	})

	// "9091" form → ":9091".
	t.Run("bare_port_form", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_PORT", "9091")
		var cfg Config
		cfg.ApplyDefaults()
		if cfg.Server.Listen != ":9091" {
			t.Fatalf("expected :9091, got %q", cfg.Server.Listen)
		}
	})

	// ":9092" form passes through unchanged.
	t.Run("colon_port_form", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_PORT", ":9092")
		var cfg Config
		cfg.ApplyDefaults()
		if cfg.Server.Listen != ":9092" {
			t.Fatalf("expected :9092, got %q", cfg.Server.Listen)
		}
	})

	// Env wins over an explicit config-file value (12-factor precedence).
	t.Run("env_overrides_config_value", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_PORT", "9093")
		cfg := Config{Server: ServerConfig{Listen: ":8080"}}
		cfg.ApplyDefaults()
		if cfg.Server.Listen != ":9093" {
			t.Fatalf("env should override config; expected :9093, got %q", cfg.Server.Listen)
		}
	})

	// Whitespace around the value is tolerated.
	t.Run("trims_whitespace", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_PORT", "  9094  ")
		var cfg Config
		cfg.ApplyDefaults()
		if cfg.Server.Listen != ":9094" {
			t.Fatalf("expected :9094 after trim, got %q", cfg.Server.Listen)
		}
	})
}

// TestApplyDefaults_ListenHostEnvOverride verifies NVR_LISTEN_HOST narrows
// server.listen's bind host (fnOS store review: no public IPv6 by default).
func TestApplyDefaults_ListenHostEnvOverride(t *testing.T) {
	t.Setenv("NVR_LISTEN_PORT", "")

	t.Run("unset_keeps_all_interfaces", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_HOST", "")
		var cfg Config
		cfg.ApplyDefaults()
		if cfg.Server.Listen != ":9090" {
			t.Fatalf("expected :9090, got %q", cfg.Server.Listen)
		}
	})
	t.Run("ipv4_host_replaces_wildcard", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_HOST", "0.0.0.0")
		var cfg Config
		cfg.ApplyDefaults()
		if cfg.Server.Listen != "0.0.0.0:9090" {
			t.Fatalf("expected 0.0.0.0:9090, got %q", cfg.Server.Listen)
		}
	})
	t.Run("host_wins_over_config_value", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_HOST", "0.0.0.0")
		cfg := Config{Server: ServerConfig{Listen: "127.0.0.1:8080"}}
		cfg.ApplyDefaults()
		if cfg.Server.Listen != "0.0.0.0:8080" {
			t.Fatalf("expected 0.0.0.0:8080, got %q", cfg.Server.Listen)
		}
	})
	t.Run("combines_with_port_env", func(t *testing.T) {
		t.Setenv("NVR_LISTEN_HOST", "0.0.0.0")
		t.Setenv("NVR_LISTEN_PORT", "9191")
		var cfg Config
		cfg.ApplyDefaults()
		if cfg.Server.Listen != "0.0.0.0:9191" {
			t.Fatalf("expected 0.0.0.0:9191, got %q", cfg.Server.Listen)
		}
	})
}
