package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMultiUserTokensAndRoles(t *testing.T) {
	adminHash, err := HashPassword("admin-pw")
	require.NoError(t, err)
	viewerHash, err := HashPassword("viewer-pw")
	require.NoError(t, err)
	provider := AuthProvider{
		GetUsers: func() []AuthUser {
			return []AuthUser{
				{Username: "admin", Hash: adminHash, Role: "admin"},
				{Username: "family", Hash: viewerHash, Role: "viewer"},
			}
		},
	}
	mw, _ := NewAuthMiddleware(provider, "", AuthRateLimitConfig{})
	var gotRole, gotUser string
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotUser, gotRole = "", ""
		if id, ok := IdentityFrom(r.Context()); ok {
			gotUser, gotRole = id.Username, id.Role
		}
		w.WriteHeader(http.StatusOK)
	}))

	t.Run("viewer token carries viewer role", func(t *testing.T) {
		tok, _ := SignSessionToken("family", viewerHash, time.Now())
		req := httptest.NewRequest(http.MethodGet, "/api/cameras", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "family", gotUser)
		assert.Equal(t, "viewer", gotRole)
	})

	t.Run("token signed with the wrong key is rejected", func(t *testing.T) {
		tok, _ := SignSessionToken("family", adminHash, time.Now())
		req := httptest.NewRequest(http.MethodGet, "/api/cameras", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		assert.Equal(t, http.StatusUnauthorized, rr.Code)
	})

	t.Run("basic auth resolves the per-user hash", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/cameras", nil)
		req.SetBasicAuth("family", "viewer-pw")
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		require.Equal(t, http.StatusOK, rr.Code)
		assert.Equal(t, "family", gotUser)
		assert.Equal(t, "viewer", gotRole)
	})
}

func TestSessionTokenSubject(t *testing.T) {
	hash, err := HashPassword("pw")
	require.NoError(t, err)
	tok, _ := SignSessionToken("family", hash, time.Now())
	sub, ok := SessionTokenSubject(tok)
	require.True(t, ok)
	assert.Equal(t, "family", sub)
	_, ok = SessionTokenSubject("garbage")
	assert.False(t, ok)
}

func TestProviderFallsBackWhenUserListHasNoHashes(t *testing.T) {
	t.Parallel()
	hash, err := HashPassword("pw")
	require.NoError(t, err)
	p := AuthProvider{
		GetUsername: func() string { return "admin" },
		GetHash:     func() string { return hash },
		// What a plaintext-only legacy config synthesises: a user with no hash.
		GetUsers: func() []AuthUser { return []AuthUser{{Username: "admin", Role: "admin"}} },
	}
	users := p.users()
	require.Len(t, users, 1)
	assert.Equal(t, hash, users[0].Hash, "legacy pair supplies the hash")
	_, ok := p.lookup("admin")
	assert.True(t, ok)
}

func TestAPIKeyCallerIsAdminIdentity(t *testing.T) {
	t.Parallel()
	hash, err := HashPassword("pw")
	require.NoError(t, err)
	mw, _ := NewAuthMiddleware(AuthProvider{
		GetUsername: func() string { return "admin" },
		GetHash:     func() string { return hash },
	}, "", AuthRateLimitConfig{})

	var got Identity
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = IdentityFrom(r.Context())
		w.WriteHeader(http.StatusOK)
	}))
	req := httptest.NewRequest(http.MethodPatch, "/api/recordings/1/ai-status", nil)
	req = req.WithContext(WithAPIKeyName(req.Context(), "vision"))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "api-key:vision", got.Username, "API-key callers are identified by key name")
	assert.Equal(t, "admin", got.Role, "API keys keep admin-equivalent access")
}
