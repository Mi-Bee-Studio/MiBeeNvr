package middleware

import "context"

// Identity is the authenticated principal for a request (#1223).
type Identity struct {
	Username string
	Role     string
}

type identityKey struct{}

// WithIdentity attaches the authenticated user and role to a context.
func WithIdentity(ctx context.Context, username, role string) context.Context {
	return context.WithValue(ctx, identityKey{}, Identity{Username: username, Role: role})
}

// IdentityFrom returns the identity set by the auth middleware.
func IdentityFrom(ctx context.Context) (Identity, bool) {
	v, ok := ctx.Value(identityKey{}).(Identity)
	return v, ok
}

// RoleFromContext is the shorthand RBAC consumes.
func RoleFromContext(ctx context.Context) string {
	if id, ok := IdentityFrom(ctx); ok {
		return id.Role
	}
	return ""
}
