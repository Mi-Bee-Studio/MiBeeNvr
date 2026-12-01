// Package authctx lets the audit middleware (which runs BEFORE auth, so that
// rejected writes are still logged) learn the authenticated identity from the
// auth middleware without an import cycle (#1223).
package authctx

import "context"

// Holder is filled by the auth middleware during the request.
type Holder struct {
	Username string
	Role     string
}

type holderKey struct{}

// WithHolder attaches a holder to the request context.
func WithHolder(ctx context.Context, h *Holder) context.Context {
	return context.WithValue(ctx, holderKey{}, h)
}

// HolderFrom returns the holder created by the audit middleware, if any.
func HolderFrom(ctx context.Context) *Holder {
	h, _ := ctx.Value(holderKey{}).(*Holder)
	return h
}
