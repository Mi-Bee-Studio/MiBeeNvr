package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/config"
	"github.com/Mi-Bee-Studio/MiBeeNvr/internal/middleware"
)

// Multi-user account management (#1257 enforcement, #1323 UI completion).
// Accounts live in auth.users (YAML); these endpoints make the same store
// manageable from the settings UI. Every mutation patches the loaded config in
// place (the #388 discipline) and persists through config.Save — the auth
// middleware reads the provider per request, so changes take effect without a
// restart. Session tokens are HMAC-signed with each account's bcrypt hash, so
// a password change invalidates that account's outstanding tokens.
//
// GET    /api/auth/me                → {username, role}      (any authenticated user)
// GET    /api/auth/users             → {users: [...]}        (admin; hashes never leave the server)
// POST   /api/auth/users             → create                (admin)
// PUT    /api/auth/users/{username}  → change role/password  (admin)
// DELETE /api/auth/users/{username}  → delete                (admin; refuses the last admin and self)

// userMutMu serializes read-modify-write-persist cycles so two concurrent
// user edits cannot silently drop each other's change.
var userMutMu sync.Mutex

type managedUser struct {
	Username string   `json:"username"`
	Role     string   `json:"role"`
	Cameras  []string `json:"cameras,omitempty"`
	Groups   []string `json:"groups,omitempty"`
}

// sanitizeScope normalizes a camera/group whitelist list.
func sanitizeScope(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// handleMe reports the authenticated principal's own identity. Every role may
// read it — the SPA uses it to hide admin-only surfaces.
//
// GET /api/auth/me
func (h *Handler) handleMe(w http.ResponseWriter, r *http.Request) {
	id, _ := middleware.IdentityFrom(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"username": id.Username, "role": id.Role,
		"cameras": id.Cameras, "groups": id.Groups,
	})
}

// handleListUsers returns the configured accounts without credential material.
//
// GET /api/auth/users
func (h *Handler) handleListUsers(w http.ResponseWriter, r *http.Request) {
	userMutMu.Lock()
	defer userMutMu.Unlock()
	users := h.materializedUsers()
	out := make([]managedUser, 0, len(users))
	for _, u := range users {
		out = append(out, managedUser{
			Username: u.Username, Role: effectiveRole(u),
			Cameras: sanitizeScope(u.Cameras), Groups: sanitizeScope(u.Groups),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

type createUserRequest struct {
	Username string   `json:"username"`
	Password string   `json:"password"`
	Role     string   `json:"role"`
	Cameras  []string `json:"cameras"`
	Groups   []string `json:"groups"`
}

// handleCreateUser adds one account.
//
// POST /api/auth/users {username, password, role}
func (h *Handler) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var req createUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(req.Username)
	if err := validateUsername(name); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	role, err := validateRole(req.Role)
	if err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := validatePassword(req.Password); err != nil {
		WriteError(w, http.StatusBadRequest, err.Error())
		return
	}

	hash, err := middleware.HashPassword(req.Password)
	if err != nil {
		logger.Error("failed to hash password", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}

	userMutMu.Lock()
	defer userMutMu.Unlock()
	users := h.materializedUsers()
	for _, u := range users {
		if u.Username == name {
			WriteError(w, http.StatusConflict, "user already exists")
			return
		}
	}
	// Copy-then-append: never alias materializedUsers' backing array.
	next := make([]config.AuthUser, len(users), len(users)+1)
	copy(next, users)
	next = append(next, config.AuthUser{
		Username: name, PasswordHash: hash, Role: role,
		Cameras: sanitizeScope(req.Cameras), Groups: sanitizeScope(req.Groups),
	})
	h.config.Auth.Users = next
	if err := h.saveUsers(w, r); err != nil {
		return
	}
	logger.Info("user created", "user", name, "role", role)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type updateUserRequest struct {
	Role     string    `json:"role"`
	Password string    `json:"password"`
	Cameras  *[]string `json:"cameras"`
	Groups   *[]string `json:"groups"`
}

// handleUpdateUser changes an account's role and/or password.
//
// PUT /api/auth/users/{username} {role?, password?}
func (h *Handler) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	var req updateUserRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.Role == "" && req.Password == "" && req.Cameras == nil && req.Groups == nil {
		WriteError(w, http.StatusBadRequest, "nothing to update — provide role, password and/or camera/group whitelist")
		return
	}
	role := ""
	if req.Role != "" {
		var err error
		role, err = validateRole(req.Role)
		if err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	var hash string
	if req.Password != "" {
		if err := validatePassword(req.Password); err != nil {
			WriteError(w, http.StatusBadRequest, err.Error())
			return
		}
		var err error
		hash, err = middleware.HashPassword(req.Password)
		if err != nil {
			logger.Error("failed to hash password", "error", err, "path", r.URL.Path)
			WriteError(w, http.StatusInternalServerError, "failed to hash password")
			return
		}
	}

	userMutMu.Lock()
	defer userMutMu.Unlock()
	users := h.materializedUsers()
	name := r.PathValue("username")
	idx := indexOfUser(users, name)
	if idx < 0 {
		WriteError(w, http.StatusNotFound, "user not found")
		return
	}
	if role != "" {
		// Downgrading or deleting the last admin would lock the operator out
		// of the management surface — refuse it the same way deletion does.
		if users[idx].Role == config.RoleAdmin && role != config.RoleAdmin && countAdminsExcept(users, name) == 0 {
			WriteError(w, http.StatusConflict, "cannot demote the last admin")
			return
		}
		users[idx].Role = role
	}
	if hash != "" {
		users[idx].PasswordHash = hash
		users[idx].Password = ""
	}
	if req.Cameras != nil {
		users[idx].Cameras = sanitizeScope(*req.Cameras)
	}
	if req.Groups != nil {
		users[idx].Groups = sanitizeScope(*req.Groups)
	}
	h.config.Auth.Users = users
	if err := h.saveUsers(w, r); err != nil {
		return
	}
	logger.Info("user updated", "user", name)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// handleDeleteUser removes one account. Guards: the operator cannot delete
// their own account (the session would die mid-request) or the last remaining
// admin (the management surface would be unreachable).
//
// DELETE /api/auth/users/{username}
func (h *Handler) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("username")

	userMutMu.Lock()
	defer userMutMu.Unlock()
	users := h.materializedUsers()
	idx := indexOfUser(users, name)
	if idx < 0 {
		WriteError(w, http.StatusNotFound, "user not found")
		return
	}
	me := ""
	if id, ok := middleware.IdentityFrom(r.Context()); ok {
		me = id.Username
	}
	if me == name {
		WriteError(w, http.StatusConflict, "cannot delete the account you are logged in as")
		return
	}
	if users[idx].Role == config.RoleAdmin && countAdminsExcept(users, name) == 0 {
		WriteError(w, http.StatusConflict, "cannot delete the last admin")
		return
	}
	// Copy-based removal: keeps the stored list independent of the
	// materializedUsers backing array.
	next := make([]config.AuthUser, 0, len(users)-1)
	next = append(next, users[:idx]...)
	next = append(next, users[idx+1:]...)
	h.config.Auth.Users = next
	if err := h.saveUsers(w, r); err != nil {
		return
	}
	logger.Info("user deleted", "user", name)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// materializedUsers returns the account list writes operate on: auth.users
// when present, otherwise the legacy single account materialized as a real
// entry (so the first UI edit turns the YAML legacy pair into auth.users —
// the documented "一旦配置 users，以 users 为准" semantics).
func (h *Handler) materializedUsers() []config.AuthUser {
	if len(h.config.Auth.Users) > 0 {
		return h.config.Auth.Users
	}
	legacy := h.config.Auth.EffectiveUsers()
	out := make([]config.AuthUser, 0, len(legacy))
	for _, u := range legacy {
		if u.Password == "" {
			out = append(out, u)
			continue
		}
		// Legacy plaintext password (auto-hashed at startup in the normal
		// path): hash it here too so a materialized entry never carries it.
		hash, err := middleware.HashPassword(u.Password)
		if err != nil {
			out = append(out, u)
			continue
		}
		out = append(out, config.AuthUser{Username: u.Username, PasswordHash: hash, Role: u.Role})
	}
	return out
}

// saveUsers persists the mutated config. Called with userMutMu held.
func (h *Handler) saveUsers(w http.ResponseWriter, r *http.Request) error {
	if err := config.Save(h.configPath, h.config); err != nil {
		logger.Error("failed to save config", "error", err, "path", r.URL.Path)
		WriteError(w, http.StatusInternalServerError, "failed to save config")
		return err
	}
	return nil
}

func indexOfUser(users []config.AuthUser, name string) int {
	for i, u := range users {
		if u.Username == name {
			return i
		}
	}
	return -1
}

func countAdminsExcept(users []config.AuthUser, name string) int {
	n := 0
	for _, u := range users {
		if u.Username != name && effectiveRole(u) == config.RoleAdmin {
			n++
		}
	}
	return n
}

func effectiveRole(u config.AuthUser) string {
	if r := config.NormalizeRole(u.Role); r != "" {
		return r
	}
	return config.RoleAdmin
}

func validateUsername(name string) error {
	if name == "" || len(name) > 64 {
		return errInvalid("username must be 1-64 characters")
	}
	for _, ch := range name {
		if ch <= ' ' || ch == ':' || ch == 0x7f {
			return errInvalid("username must not contain whitespace, ':' or control characters")
		}
	}
	return nil
}

func validateRole(role string) (string, error) {
	if role == "" {
		return config.RoleViewer, nil
	}
	if r := config.NormalizeRole(role); r != "" {
		return r, nil
	}
	return "", errInvalid("role must be one of: admin, operator, viewer")
}

func validatePassword(password string) error {
	if len(password) < 8 {
		return errInvalid("password must be at least 8 characters")
	}
	return nil
}

type invalidRequestError string

func (e invalidRequestError) Error() string { return string(e) }

func errInvalid(msg string) error { return invalidRequestError(msg) }
