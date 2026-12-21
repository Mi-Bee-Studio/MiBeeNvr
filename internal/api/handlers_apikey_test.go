package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/api/systemapi"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

func setupAPIKeyTestHandler(t *testing.T) (*Handler, *middleware.APIKeyStore) {
	t.Helper()
	db, store := setupTestDB(t)
	cfgPath := filepath.Join(t.TempDir(), "test-config.yaml")
	err := os.WriteFile(cfgPath, []byte("version: \"1.0\"\n"), 0o644)
	require.NoError(t, err)
	cfg := &config.Config{Version: "1.0"}
	h := NewHandler(db, store, noopAuthMW(), cfg, nil, nil, cfgPath, nil, nil, nil, nil, nil, nil)
	keyStore := middleware.NewAPIKeyStore()
	h.SetAPIKeyStore(keyStore)
	return h, keyStore
}

func postGenerateKey(t *testing.T, h *Handler, name string) string {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"name": name})
	req := httptest.NewRequest(http.MethodPost, "/api/settings/api-keys", bytes.NewReader(b))
	rec := httptest.NewRecorder()
	systemapi.HandleGenerateAPIKey(systemDeps(h), rec, req)
	require.Equal(t, http.StatusCreated, rec.Code)
	var resp struct {
		Key string `json:"key"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	return resp.Key
}

func deleteRevokeKey(t *testing.T, h *Handler, name string) {
	t.Helper()
	r := chi.NewRouter()
	deps := systemDeps(h)
	r.Delete("/api/settings/api-keys/{name}", func(w http.ResponseWriter, req *http.Request) {
		systemapi.HandleRevokeAPIKey(deps, w, req)
	})
	req := httptest.NewRequest(http.MethodDelete, "/api/settings/api-keys/"+name, nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
}

// Minted keys must authenticate immediately (no restart) and revoked keys
// must stop authenticating on the next request (#335).
func TestAPIKeyHotReloadViaHandlers(t *testing.T) {
	t.Parallel()
	h, keyStore := setupAPIKeyTestHandler(t)

	key := postGenerateKey(t, h, "dads-phone")
	_, ok := keyStore.Lookup(key)
	require.True(t, ok, "minted key must be valid immediately")

	deleteRevokeKey(t, h, "dads-phone")
	_, ok = keyStore.Lookup(key)
	require.False(t, ok, "revoked key must be invalid on next request")
}

func TestBuildAPIKeyInfoIncludesRevokedAndLastUsed(t *testing.T) {
	t.Parallel()
	h, keyStore := setupAPIKeyTestHandler(t)

	key := postGenerateKey(t, h, "tablet")
	_, ok := keyStore.Lookup(key)
	require.True(t, ok)
	require.NotZero(t, keyStore.LastUsed()["tablet"], "lookup should record last-used")

	deleteRevokeKey(t, h, "tablet")
	// The middleware store drops revoked keys, but the list API keeps showing
	// them (with the revoked flag + last-used) for audit.
	info := systemapi.BuildAPIKeyInfo(h.config.APIKeys, systemapi.APIKeyLastUsed(systemDeps(h)))
	require.Len(t, info, 1)
	require.Equal(t, "tablet", info[0]["name"])
	require.Equal(t, true, info[0]["revoked"])
	require.NotEmpty(t, info[0]["last_used"], "revoked key should still report last-used")
}

func TestBuildAPIKeyInfoNoStore(t *testing.T) {
	t.Parallel()
	keys := []config.APIKeyConfig{
		{Key: "mbv_abcdef1234567890", Name: "vision", Revoked: false},
	}
	info := systemapi.BuildAPIKeyInfo(keys, nil)
	require.Len(t, info, 1)
	require.Equal(t, false, info[0]["revoked"])
	_, hasLastUsed := info[0]["last_used"]
	require.False(t, hasLastUsed, "no store wired → no last_used field")
}

// mintExpectStatus posts a generate request and returns (key, statusCode).
func mintExpectStatus(t *testing.T, h *Handler, name string) (string, int) {
	t.Helper()
	b, _ := json.Marshal(map[string]string{"name": name})
	req := httptest.NewRequest(http.MethodPost, "/api/settings/api-keys", bytes.NewReader(b))
	rec := httptest.NewRecorder()
	systemapi.HandleGenerateAPIKey(systemDeps(h), rec, req)
	var resp struct {
		Key string `json:"key"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	return resp.Key, rec.Code
}

// Duplicate ACTIVE names are rejected at mint time (409) — a name that only
// exists in revoked history can be reused for re-pairing (#705).
func TestGenerateAPIKeyRejectsDuplicateActiveName(t *testing.T) {
	t.Parallel()
	h, _ := setupAPIKeyTestHandler(t)

	_, code := mintExpectStatus(t, h, "dad-phone")
	require.Equal(t, http.StatusCreated, code)

	_, code = mintExpectStatus(t, h, "dad-phone")
	require.Equal(t, http.StatusConflict, code, "duplicate active name must be rejected")

	// Re-using the name after revocation is the re-pairing flow — allowed.
	deleteRevokeKey(t, h, "dad-phone")
	_, code = mintExpectStatus(t, h, "dad-phone")
	require.Equal(t, http.StatusCreated, code, "revoked name must be reusable")
}

// Revoke-by-name must mark ALL entries with that name — legacy/restored configs
// can carry duplicates, and stopping at the first match left the newer key
// authorized while reporting success (#705).
func TestRevokeAPIKeyMarksAllDuplicates(t *testing.T) {
	t.Parallel()
	h, keyStore := setupAPIKeyTestHandler(t)

	// Simulate a restored config with two active entries sharing a name.
	h.config.APIKeys = []config.APIKeyConfig{
		{Key: "mbv_" + strings.Repeat("a", 40), Name: "tablet"},
		{Key: "mbv_" + strings.Repeat("b", 40), Name: "tablet"},
	}
	systemapi.SyncAPIKeyStore(systemDeps(h))
	_, ok := keyStore.Lookup("mbv_" + strings.Repeat("a", 40))
	require.True(t, ok)

	r := chi.NewRouter()
	deps := systemDeps(h)
	r.Delete("/api/settings/api-keys/{name}", func(w http.ResponseWriter, req *http.Request) {
		systemapi.HandleRevokeAPIKey(deps, w, req)
	})
	req := httptest.NewRequest(http.MethodDelete, "/api/settings/api-keys/tablet", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Status string `json:"status"`
		Count  int    `json:"count"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, "revoked", resp.Status)
	require.Equal(t, 2, resp.Count, "both duplicate entries must be revoked")

	for _, k := range h.config.APIKeys {
		require.True(t, k.Revoked, "config entry %s must be revoked", k.Name)
	}
	_, ok = keyStore.Lookup("mbv_" + strings.Repeat("a", 40))
	require.False(t, ok, "first duplicate must stop authenticating")
	_, ok = keyStore.Lookup("mbv_" + strings.Repeat("b", 40))
	require.False(t, ok, "second duplicate must stop authenticating")
}

// Cleanup purges revoked entries and active keys that were never used since
// the store started, but keeps keys referenced by a configured consumer
// instance so cleanup can never strand a live config.
func TestCleanupAPIKeysRemovesRevokedAndUnused(t *testing.T) {
	t.Parallel()
	h, keyStore := setupAPIKeyTestHandler(t)

	usedKey := "mbv_" + strings.Repeat("a", 40)
	unusedKey := "mbv_" + strings.Repeat("b", 40)
	referencedKey := "mbv_" + strings.Repeat("c", 40)
	revokedKey := "mbv_" + strings.Repeat("d", 40)
	revokedUsedKey := "mbv_" + strings.Repeat("e", 40)
	h.config.APIKeys = []config.APIKeyConfig{
		{Key: usedKey, Name: "used"},
		{Key: unusedKey, Name: "unused"},
		{Key: referencedKey, Name: "referenced"},
		{Key: revokedKey, Name: "revoked", Revoked: true},
		{Key: revokedUsedKey, Name: "revoked-used", Revoked: true},
	}
	h.config.Vision.Instances = []config.VisionInstance{
		{Name: "consumer", URL: "http://127.0.0.1:9091", APIKeyName: "referenced"},
	}
	systemapi.SyncAPIKeyStore(systemDeps(h))
	_, ok := keyStore.Lookup(usedKey)
	require.True(t, ok, "used key should be in the live store")
	require.NotZero(t, keyStore.LastUsed()["used"])

	req := httptest.NewRequest(http.MethodPost, "/api/settings/api-keys/cleanup", nil)
	rec := httptest.NewRecorder()
	systemapi.HandleCleanupAPIKeys(systemDeps(h), rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Removed int      `json:"removed"`
		Names   []string `json:"names"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, 3, resp.Removed)
	require.Equal(t, []string{"unused", "revoked", "revoked-used"}, resp.Names)

	require.Len(t, h.config.APIKeys, 2)
	require.Equal(t, []string{"used", "referenced"}, []string{h.config.APIKeys[0].Name, h.config.APIKeys[1].Name})

	// Removed keys must stop authenticating immediately (no restart).
	_, ok = keyStore.Lookup(unusedKey)
	require.False(t, ok, "unused key must stop authenticating")
	_, ok = keyStore.Lookup(usedKey)
	require.True(t, ok, "used key must keep authenticating")
	_, ok = keyStore.Lookup(referencedKey)
	require.True(t, ok, "referenced key must keep authenticating")
}

// Without a live last-used store, only revoked entries are safe to purge —
// never treat every active key as unused.
func TestCleanupAPIKeysWithoutStoreOnlyRemovesRevoked(t *testing.T) {
	t.Parallel()
	h, _ := setupAPIKeyTestHandler(t)
	h.SetAPIKeyStore(nil)
	h.config.APIKeys = []config.APIKeyConfig{
		{Key: "mbv_" + strings.Repeat("a", 40), Name: "active"},
		{Key: "mbv_" + strings.Repeat("b", 40), Name: "revoked", Revoked: true},
	}

	req := httptest.NewRequest(http.MethodPost, "/api/settings/api-keys/cleanup", nil)
	rec := httptest.NewRecorder()
	systemapi.HandleCleanupAPIKeys(systemDeps(h), rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var resp struct {
		Removed int      `json:"removed"`
		Names   []string `json:"names"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
	require.Equal(t, 1, resp.Removed)
	require.Equal(t, []string{"revoked"}, resp.Names)
	require.Len(t, h.config.APIKeys, 1)
	require.Equal(t, "active", h.config.APIKeys[0].Name)
}
