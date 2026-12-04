package auth

import (
	"context"

	"github.com/ml307c/locsrv/internal/domain"
)

// Principal is the authenticated identity attached to a request.
type Principal struct {
	UserID     int64
	UserUUID   string
	Role       string
	TenantID   *int64  // nil for superadmin
	TenantUUID *string // nil for superadmin
}

// IsSuper reports whether the principal is a platform super admin.
func (p Principal) IsSuper() bool { return p.Role == domain.RoleSuperadmin }

// CanManageUsers reports whether the principal may create/edit users.
func (p Principal) CanManageUsers() bool {
	return p.Role == domain.RoleSuperadmin || p.Role == domain.RoleAdmin
}

// CanWrite reports whether the principal may mutate devices/config/commands.
func (p Principal) CanWrite() bool {
	return p.Role != domain.RoleViewer
}

type ctxKey struct{}

// WithPrincipal stores the principal in the context.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext extracts the principal previously stored by the auth middleware.
func FromContext(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}
