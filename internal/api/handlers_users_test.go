package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/audit"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/storage"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// usersTestEnv builds a Handler wired with a REAL auth middleware (multi-user
// provider) and a config persisted to a temp path — the full stack the user
// management endpoints run through in production.
type usersTestEnv struct {
	h          *Handler
	cfg        *config.Config
	configPath string
}

func newUsersTestEnv(t *testing.T, users []config.AuthUser) *usersTestEnv {
	t.Helper()
	db, _ := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	return newUsersTestEnvWithDB(t, db, users)
}

func newUsersTestEnvWithDB(t *testing.T, db *storage.DB, users []config.AuthUser) *usersTestEnv {
	t.Helper()
	store, err := storage.NewManager(filepath.Join(t.TempDir(), "storage"))
	require.NoError(t, err)

	for i := range users {
		if users[i].Password != "" && users[i].PasswordHash == "" {
			hash, err := middleware.HashPassword(users[i].Password)
			require.NoError(t, err)
			users[i].PasswordHash = hash
			users[i].Password = ""
		}
		if users[i].Role == "" {
			users[i].Role = config.RoleAdmin
		}
	}

	cfg := &config.Config{}
	cfg.Auth.Username = users[0].Username
	cfg.Auth.PasswordHash = users[0].PasswordHash
	cfg.Auth.Users = users

	authMW, _ := middleware.NewAuthMiddleware(middleware.AuthProvider{
		GetUsername: func() string { return cfg.Auth.Username },
		GetHash:     func() string { return cfg.Auth.PasswordHash },
		GetUsers: func() []middleware.AuthUser {
			list := cfg.Auth.EffectiveUsers()
			out := make([]middleware.AuthUser, 0, len(list))
			for _, u := range list {
				out = append(out, middleware.AuthUser{
					Username: u.Username, Hash: u.PasswordHash, Role: u.Role,
					Cameras: u.Cameras, Groups: u.Groups,
				})
			}
			return out
		},
	}, "", middleware.AuthRateLimitConfig{})

	dir := t.TempDir()
	configPath := filepath.Join(dir, "config.yaml")
	h := NewHandler(db, store, authMW, cfg, nil, nil, configPath, nil, nil, nil, nil, nil, nil)
	return &usersTestEnv{h: h, cfg: cfg, configPath: configPath}
}

func (e *usersTestEnv) do(t *testing.T, method, path, body, username, password string) *httptest.ResponseRecorder {
	t.Helper()
	return doRequest(t, e.h.Routes(), method, path, strings.NewReader(body), username, password)
}

func adminUsers() []config.AuthUser {
	return []config.AuthUser{
		{Username: "admin", Password: "admin-pass-123", Role: config.RoleAdmin},
		{Username: "family", Password: "family-pass-123", Role: config.RoleViewer},
	}
}

func TestUsersListHidesCredentials(t *testing.T) {
	env := newUsersTestEnv(t, adminUsers())
	res := env.do(t, http.MethodGet, "/api/auth/users", "", "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	body := res.Body.String()
	assert.Contains(t, body, `"username":"family"`)
	assert.NotContains(t, body, "family-pass-123")
	assert.NotContains(t, body, "password_hash")
}

func TestUsersCreateUpdateDeleteFlow(t *testing.T) {
	env := newUsersTestEnv(t, adminUsers())

	// Create an operator.
	res := env.do(t, http.MethodPost, "/api/auth/users",
		`{"username":"ops","password":"ops-pass-1234","role":"operator"}`, "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)

	// The new account can log in immediately (hot reload — no restart).
	res = env.do(t, http.MethodGet, "/api/auth/me", "", "ops", "ops-pass-1234")
	require.Equal(t, http.StatusOK, res.Code)
	assert.Contains(t, res.Body.String(), `"role":"operator"`)

	// Duplicate and invalid creates are rejected.
	res = env.do(t, http.MethodPost, "/api/auth/users",
		`{"username":"ops","password":"ops-pass-1234","role":"viewer"}`, "admin", "admin-pass-123")
	assert.Equal(t, http.StatusConflict, res.Code)
	res = env.do(t, http.MethodPost, "/api/auth/users",
		`{"username":"x","password":"short","role":"viewer"}`, "admin", "admin-pass-123")
	assert.Equal(t, http.StatusBadRequest, res.Code)
	res = env.do(t, http.MethodPost, "/api/auth/users",
		`{"username":"y","password":"long-enough-pw","role":"superuser"}`, "admin", "admin-pass-123")
	assert.Equal(t, http.StatusBadRequest, res.Code)

	// Reset the operator's password; old credential stops working at once.
	res = env.do(t, http.MethodPut, "/api/auth/users/ops",
		`{"password":"ops-new-pass-99"}`, "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	res = env.do(t, http.MethodGet, "/api/auth/me", "", "ops", "ops-pass-1234")
	assert.Equal(t, http.StatusUnauthorized, res.Code)
	res = env.do(t, http.MethodGet, "/api/auth/me", "", "ops", "ops-new-pass-99")
	assert.Equal(t, http.StatusOK, res.Code)

	// Demote to viewer, then delete.
	res = env.do(t, http.MethodPut, "/api/auth/users/ops", `{"role":"viewer"}`, "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	res = env.do(t, http.MethodDelete, "/api/auth/users/ops", "", "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	res = env.do(t, http.MethodGet, "/api/auth/me", "", "ops", "ops-new-pass-99")
	assert.Equal(t, http.StatusUnauthorized, res.Code)
	res = env.do(t, http.MethodDelete, "/api/auth/users/ghost", "", "admin", "admin-pass-123")
	assert.Equal(t, http.StatusNotFound, res.Code)
}

func TestUsersLastAdminAndSelfGuards(t *testing.T) {
	env := newUsersTestEnv(t, adminUsers())

	// Deleting the only admin is refused.
	res := env.do(t, http.MethodDelete, "/api/auth/users/admin", "", "admin", "admin-pass-123")
	assert.Equal(t, http.StatusConflict, res.Code)
	// Demoting the only admin is refused too.
	res = env.do(t, http.MethodPut, "/api/auth/users/admin", `{"role":"viewer"}`, "admin", "admin-pass-123")
	assert.Equal(t, http.StatusConflict, res.Code)

	// Self-delete is refused even when another admin exists.
	res = env.do(t, http.MethodPost, "/api/auth/users",
		`{"username":"admin2","password":"admin2-pass-123","role":"admin"}`, "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	res = env.do(t, http.MethodDelete, "/api/auth/users/admin", "", "admin", "admin-pass-123")
	assert.Equal(t, http.StatusConflict, res.Code)
	// …but the OTHER admin can be deleted by the first one.
	res = env.do(t, http.MethodDelete, "/api/auth/users/admin2", "", "admin", "admin-pass-123")
	assert.Equal(t, http.StatusOK, res.Code)
}

func TestUsersRBAC(t *testing.T) {
	env := newUsersTestEnv(t, adminUsers())

	// Viewer: management surface invisible (403), own identity readable.
	res := env.do(t, http.MethodGet, "/api/auth/users", "", "family", "family-pass-123")
	assert.Equal(t, http.StatusForbidden, res.Code)
	res = env.do(t, http.MethodPost, "/api/auth/users",
		`{"username":"z","password":"z-pass-12345","role":"admin"}`, "family", "family-pass-123")
	assert.Equal(t, http.StatusForbidden, res.Code)
	res = env.do(t, http.MethodGet, "/api/auth/me", "", "family", "family-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	assert.Contains(t, res.Body.String(), `"role":"viewer"`)

	// Operator can act on cameras but not on accounts.
	env.do(t, http.MethodPost, "/api/auth/users",
		`{"username":"o2","password":"o2-pass-12345","role":"operator"}`, "admin", "admin-pass-123")
	res = env.do(t, http.MethodDelete, "/api/auth/users/family", "", "o2", "o2-pass-12345")
	assert.Equal(t, http.StatusForbidden, res.Code)
}

func TestUsersLegacyMaterialization(t *testing.T) {
	// Legacy single-account config (no auth.users): the first write must
	// materialize the legacy admin into the users list, never drop it.
	env := newUsersTestEnv(t, []config.AuthUser{{Username: "admin", Password: "admin-pass-123"}})
	env.cfg.Auth.Users = nil // simulate the legacy YAML shape

	res := env.do(t, http.MethodPost, "/api/auth/users",
		`{"username":"family","password":"family-pass-123","role":"viewer"}`, "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)

	res = env.do(t, http.MethodGet, "/api/auth/users", "", "admin", "admin-pass-123")
	body := res.Body.String()
	assert.Contains(t, body, `"username":"admin"`)
	assert.Contains(t, body, `"username":"family"`)

	// The persisted YAML now carries both accounts under auth.users.
	data, err := os.ReadFile(env.configPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), "users:")
	assert.Contains(t, string(data), "family")
	assert.NotContains(t, string(data), "admin-pass-123") // plaintext never persisted
}

func TestAuditResultFilter(t *testing.T) {
	// Install the process-wide audit writer so the denied write is recorded.
	db, _ := setupTestDB(t)
	t.Cleanup(func() { db.Close() })
	SetAuditLogger(audit.New(db, time.Hour))
	t.Cleanup(StopAuditLogger)

	env := newUsersTestEnvWithDB(t, db, adminUsers())

	// A denied write (viewer hitting the admin surface) lands in the audit log;
	// the result filter narrows it server-side. The writer flushes on a 1s
	// ticker, so poll briefly before asserting.
	env.do(t, http.MethodPost, "/api/auth/users",
		`{"username":"z","password":"z-pass-12345","role":"admin"}`, "family", "family-pass-123")

	var deniedBody string
	require.Eventually(t, func() bool {
		res := env.do(t, http.MethodGet, "/api/audit?result=denied", "", "admin", "admin-pass-123")
		if res.Code != http.StatusOK {
			return false
		}
		deniedBody = res.Body.String()
		return strings.Contains(deniedBody, `"result":"denied"`)
	}, 5*time.Second, 200*time.Millisecond)
	assert.NotContains(t, deniedBody, `"result":"success"`)

	res := env.do(t, http.MethodGet, "/api/audit?result=success", "", "admin", "admin-pass-123")
	require.Equal(t, http.StatusOK, res.Code)
	assert.NotContains(t, res.Body.String(), `"result":"denied"`)
}
