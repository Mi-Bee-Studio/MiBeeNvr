package storage

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNewWithOptionsAppliesBudgets pins the two knobs the resource governor
// passes in: the per-connection page cache (DSN pragma, so every pooled
// connection inherits it) and the read-pool size.
func TestNewWithOptionsAppliesBudgets(t *testing.T) {
	db, err := NewWithOptions(filepath.Join(t.TempDir(), "opt.db"), Options{SQLiteCacheMB: 8, ReadPoolSize: 3})
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	var cacheKB int
	require.NoError(t, db.db.QueryRow("PRAGMA cache_size").Scan(&cacheKB))
	assert.Equal(t, -8*1024, cacheKB, "cache_size is negative KiB")

	stats, ok := db.ReadPoolStats()
	require.True(t, ok)
	assert.Equal(t, 3, stats.MaxOpenConnections)
}

// TestNewDefaultsPreserveHistoricalBudgets guards the zero-value contract:
// callers that do not pass Options keep 20 MiB per connection and 5 readers.
func TestNewDefaultsPreserveHistoricalBudgets(t *testing.T) {
	db, err := New(filepath.Join(t.TempDir(), "default.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	var cacheKB int
	require.NoError(t, db.db.QueryRow("PRAGMA cache_size").Scan(&cacheKB))
	assert.Equal(t, -20000, cacheKB)

	stats, ok := db.ReadPoolStats()
	require.True(t, ok)
	assert.Equal(t, defaultReadPoolSize, stats.MaxOpenConnections)
}
