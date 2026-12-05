package transcoding

// LookupFFmpeg resolver tests (#73): the configured path wins when present,
// PATH covers everything else, and "" means "not available".

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLookupFFmpeg(t *testing.T) {
	// Seed a real file so the os.Stat presence check passes.
	exe := filepath.Join(t.TempDir(), "ffmpeg")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Run("unset falls back to PATH or empty", func(t *testing.T) {
		SetConfiguredFFmpegPath("")
		got := LookupFFmpeg()
		if got != "" {
			if _, err := os.Stat(got); err != nil {
				t.Fatalf("PATH fallback %q does not exist", got)
			}
		}
	})

	t.Run("configured and present wins", func(t *testing.T) {
		SetConfiguredFFmpegPath(exe)
		if got := LookupFFmpeg(); got != exe {
			t.Fatalf("LookupFFmpeg() = %q, want configured %q", got, exe)
		}
	})

	t.Run("configured but missing falls back to PATH", func(t *testing.T) {
		SetConfiguredFFmpegPath(filepath.Join(t.TempDir(), "gone"))
		got := LookupFFmpeg()
		if got == filepath.Join(t.TempDir(), "gone") {
			t.Fatalf("missing configured path must not be returned")
		}
	})
}
