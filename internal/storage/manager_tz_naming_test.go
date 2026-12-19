package storage

import (
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Disk naming (hour buckets + filename wall clock) and its parse-back
// (parseRecordingName) must stay in the same process-local zone: main.go pins
// time.Local to the configured display timezone pre-goroutine, so a container
// without TZ names folders in the configured zone instead of UTC (fnOS store
// report 2026-12-15: folder names 8h behind Asia/Shanghai). This pins the
// naming↔parse closure whatever zone the process runs in; the global
// time.Local itself is never swapped here — CI runs -race and unrelated
// package goroutines may read Local concurrently.
func TestSegmentNamingMatchesProcessLocalZone(t *testing.T) {
	dir := t.TempDir()
	m, err := NewManager(dir)
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}

	_, finalPath, err := m.CreateSegment("cam-tz", "h264")
	if err != nil {
		t.Fatalf("CreateSegment: %v", err)
	}

	name := filepath.Base(finalPath)
	info, ok := parseRecordingName(name, "cam-tz")
	if !ok {
		t.Fatalf("parseRecordingName(%q) rejected", name)
	}
	// Parse-back in process-local time must yield ~now: a UTC-assumed parse
	// under a non-UTC Local (or vice versa) would drift by the zone offset.
	if info.startedAt.Location() != time.Local {
		t.Fatalf("parse zone %v, want time.Local", info.startedAt.Location())
	}
	if diff := time.Since(info.startedAt); diff < -5*time.Second || diff > 5*time.Second {
		t.Fatalf("filename wall clock %s not ~now in process-local zone (diff %s)", info.startedAt, diff)
	}
	// The hour bucket must be derived from the same wall clock as the name.
	wantHourDir := filepath.Join(dir, "cam-tz",
		info.startedAt.Format("200601"), info.startedAt.Format("02"), info.startedAt.Format("15"))
	if !strings.HasPrefix(finalPath, wantHourDir+string(filepath.Separator)) {
		t.Fatalf("hour bucket mismatch:\n got %s\nwant prefix %s", finalPath, wantHourDir)
	}
}
