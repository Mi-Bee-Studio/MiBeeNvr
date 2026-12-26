package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
	"github.com/stretchr/testify/require"
)

const (
	testAdminUser  = "admin"
	testAdminPass  = "test-admin-password-123"
	testViewerUser = "viewer1"
	testViewerPass = "test-viewer-password-123"
)

// loginTestHandler builds a handler with the legacy admin pair plus a viewer
// account in auth.users (the default state after adding a non-admin user).
func loginTestHandler(t *testing.T) *Handler {
	t.Helper()
	adminHash, err := middleware.HashPassword(testAdminPass)
	require.NoError(t, err)
	viewerHash, err := middleware.HashPassword(testViewerPass)
	require.NoError(t, err)
	cfg := &config.Config{Auth: config.AuthConfig{
		Username:     testAdminUser,
		PasswordHash: adminHash,
		Users: []config.AuthUser{
			{Username: testAdminUser, PasswordHash: adminHash, Role: config.RoleAdmin},
			{Username: testViewerUser, PasswordHash: viewerHash, Role: config.RoleViewer},
		},
	}}
	authMW, _ := middleware.NewAuthMiddleware(middleware.AuthProvider{
		GetUsername: func() string { return cfg.Auth.Username },
		GetHash:     func() string { return cfg.Auth.PasswordHash },
		GetUsers: func() []middleware.AuthUser {
			users := cfg.Auth.EffectiveUsers()
			out := make([]middleware.AuthUser, 0, len(users))
			for _, u := range users {
				out = append(out, middleware.AuthUser{Username: u.Username, Hash: u.PasswordHash, Role: u.Role})
			}
			return out
		},
	}, "", middleware.AuthRateLimitConfig{})
	return &Handler{config: cfg, authMW: authMW}
}

func loginTokenResponse(t *testing.T, rec *httptest.ResponseRecorder) (status int, token, sub string) {
	t.Helper()
	var resp struct {
		Token string `json:"token"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	sub, _ = middleware.SessionTokenSubject(resp.Token)
	return rec.Code, resp.Token, sub
}

func viewerSessionToken(t *testing.T, h *Handler) string {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
		strings.NewReader(`{"username":"`+testViewerUser+`","password":"`+testViewerPass+`"}`))
	rec := httptest.NewRecorder()
	h.handleLogin(rec, req)
	code, tok, sub := loginTokenResponse(t, rec)
	require.Equal(t, http.StatusOK, code, rec.Body.String())
	require.Equal(t, testViewerUser, sub)
	return tok
}

// TestLogin_SessionTokenCannotMintToken: a session token is not login
// credentials. The auth middleware checks mbs_ tokens before BasicAuth, so
// replaying a low-privilege token on POST /api/auth/login must never mint a
// token (especially not for the primary admin via the config fallback), even
// if Basic/body credentials are attached to the same request.
func TestLogin_SessionTokenCannotMintToken(t *testing.T) {
	h := loginTestHandler(t)
	vtok := viewerSessionToken(t, h)

	cases := []struct {
		name   string
		method func() *http.Request
	}{
		{"bearer replay", func() *http.Request {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
			req.Header.Set("Authorization", "Bearer "+vtok)
			return req
		}},
		{"query replay", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "/api/auth/login?token="+vtok, nil)
		}},
		{"bearer plus body admin credentials", func() *http.Request {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
				strings.NewReader(`{"username":"`+testAdminUser+`","password":"`+testAdminPass+`"}`))
			req.Header.Set("Authorization", "Bearer "+vtok)
			return req
		}},
		{"query plus basic admin credentials", func() *http.Request {
			req := httptest.NewRequest(http.MethodPost, "/api/auth/login?token="+vtok, nil)
			req.SetBasicAuth(testAdminUser, testAdminPass)
			return req
		}},
		{"query plus body admin credentials", func() *http.Request {
			return httptest.NewRequest(http.MethodPost, "/api/auth/login?token="+vtok,
				strings.NewReader(`{"username":"`+testAdminUser+`","password":"`+testAdminPass+`"}`))
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.handleLogin(rec, tc.method())
			code, tok, sub := loginTokenResponse(t, rec)
			require.Equal(t, http.StatusUnauthorized, code, rec.Body.String())
			require.Empty(t, tok)
			require.NotEqual(t, testAdminUser, sub)
		})
	}
}

// TestLogin_NormalFlowsUnaffected guards real credential logins and role scope.
func TestLogin_NormalFlowsUnaffected(t *testing.T) {
	h := loginTestHandler(t)

	t.Run("admin body login", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
			strings.NewReader(`{"username":"`+testAdminUser+`","password":"`+testAdminPass+`"}`))
		rec := httptest.NewRecorder()
		h.handleLogin(rec, req)
		code, tok, sub := loginTokenResponse(t, rec)
		require.Equal(t, http.StatusOK, code, rec.Body.String())
		require.NotEmpty(t, tok)
		require.Equal(t, testAdminUser, sub)
	})

	t.Run("admin basic login", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", nil)
		req.SetBasicAuth(testAdminUser, testAdminPass)
		rec := httptest.NewRecorder()
		h.handleLogin(rec, req)
		code, _, sub := loginTokenResponse(t, rec)
		require.Equal(t, http.StatusOK, code, rec.Body.String())
		require.Equal(t, testAdminUser, sub)
	})

	t.Run("viewer body login scoped to viewer", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
			strings.NewReader(`{"username":"`+testViewerUser+`","password":"`+testViewerPass+`"}`))
		rec := httptest.NewRecorder()
		h.handleLogin(rec, req)
		code, tok, sub := loginTokenResponse(t, rec)
		require.Equal(t, http.StatusOK, code, rec.Body.String())
		require.NotEmpty(t, tok)
		require.Equal(t, testViewerUser, sub)

		probe := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, ok := middleware.IdentityFrom(r.Context())
			if !ok {
				w.Write([]byte("NO-IDENTITY"))
				return
			}
			_, _ = w.Write([]byte(id.Username + "/" + id.Role))
		})
		preq := httptest.NewRequest(http.MethodGet, "/api/auth/me", nil)
		preq.Header.Set("Authorization", "Bearer "+tok)
		prec := httptest.NewRecorder()
		h.authMW(probe).ServeHTTP(prec, preq)
		require.Equal(t, testViewerUser+"/viewer", prec.Body.String())
	})

	t.Run("wrong password rejected", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login",
			strings.NewReader(`{"username":"`+testAdminUser+`","password":"wrong-password"}`))
		rec := httptest.NewRecorder()
		h.handleLogin(rec, req)
		require.Equal(t, http.StatusUnauthorized, rec.Code)
	})
}
