package diagnostics

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedact(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"url credentials", "rtsp://admin:secret@10.0.0.5:554/ch1", "rtsp://***:***@***.***.***.***:554/ch1"},
		{"api key", "key=mbv_0123456789abcdef0123456789abcdef01234567", "key=mbv_***"},
		{"session token", "mbs_eyJhbGciOiJIUzI1NiJ9.payload.sig", "mbs_***"},
		{"enc value", "password: ENC:AES256:abcdefghijklmnop==", "password: ENC:***"},
		{"ipv4 only", "host 192.168.1.10 port 554", "host ***.***.***.*** port 554"},
		{"ipv6", "peer fe80:0:0:0:1:2:3:4 up", "peer *** up"},
		{"version untouched", "v0.15.0-49-g9b63a5ae", "v0.15.0-49-g9b63a5ae"},
		{"timestamp untouched", "at 22:25:00 ok", "at 22:25:00 ok"},
		{"plain text untouched", "camera offline twice", "camera offline twice"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, Redact(tc.in))
		})
	}
}

func TestCollectBundle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "mibee-nvr.db")
	require.NoError(t, os.WriteFile(dbPath, make([]byte, 128), 0o600))
	require.NoError(t, os.WriteFile(dbPath+"-wal", make([]byte, 64), 0o600))

	now := time.Now()
	files, err := Collect(now, Input{
		AppVersion:  "v0.15.0-49-g9b63a5ae",
		SPABuild:    "v0.15.0-49-gaf71081b",
		Deployment:  "binary",
		StartedAt:   now.Add(-90 * time.Second),
		DiskTotal:   1000,
		DiskUsed:    550,
		MemTotal:    4 << 30,
		MemAvail:    3 << 30,
		CgroupLimit: 0,
		CPUCores:    4,
		DBPath:      dbPath,
		DBCounts:    map[string]int64{"cameras": 14, "recordings": 12345},
		ConfigSummary: map[string]any{
			"cameras_total": 14,
			"example_url":   "rtsp://admin:hunter2@192.168.1.10/stream",
			"api_key":       "mbv_0123456789abcdef0123456789abcdef01234567",
			"nested":        []any{"1.2.3.4", map[string]any{"token": "mbs_abcdefghijklmnop"}},
		},
	})
	require.NoError(t, err)
	require.Len(t, files, 5)

	byName := map[string][]byte{}
	for _, f := range files {
		byName[f.Name] = f.Data
	}
	for _, want := range []string{"manifest.json", "system.json", "database.json", "config-summary.json", "README.txt"} {
		assert.Contains(t, byName, want)
	}

	var manifest map[string]any
	require.NoError(t, json.Unmarshal(byName["manifest.json"], &manifest))
	assert.Equal(t, Schema, manifest["schema"])
	assert.Equal(t, "v0.15.0-49-g9b63a5ae", manifest["app_version"])
	assert.Equal(t, float64(90), manifest["uptime_seconds"])

	var db map[string]any
	require.NoError(t, json.Unmarshal(byName["database.json"], &db))
	sizes, ok := db["file_bytes"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(128), sizes["main"])
	assert.Equal(t, float64(64), sizes["wal"])

	// Nothing secret may survive anywhere in the bundle.
	all := string(append(append(append(byName["config-summary.json"], byName["manifest.json"]...), byName["system.json"]...), byName["database.json"]...))
	for _, secret := range []string{"hunter2", "192.168.1.10", "1.2.3.4", "mbv_0123", "mbs_abcdef"} {
		assert.NotContains(t, all, secret)
	}
}

func TestCollectEmptyInputIsUsable(t *testing.T) {
	t.Parallel()
	files, err := Collect(time.Now(), Input{})
	require.NoError(t, err)
	assert.Len(t, files, 5)
}
