package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// CreatePasswordReset records a reset-token hash for the active user with this email.
// Returns the user's display name (for the email) and whether a user existed — callers
// should respond identically either way so the endpoint doesn't reveal account existence.
func (s *Store) CreatePasswordReset(ctx context.Context, email, tokenHash string, expires time.Time) (name string, ok bool, err error) {
	var uid int64
	err = s.Pool.QueryRow(ctx, `SELECT id, COALESCE(name,'') FROM users WHERE email = $1 AND status = 'active'`, email).Scan(&uid, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO password_reset_tokens (user_id, token_hash, expires_at) VALUES ($1,$2,$3)`,
		uid, tokenHash, expires)
	return name, err == nil, err
}

// ConsumePasswordReset validates + single-uses a reset token, returning the user id.
func (s *Store) ConsumePasswordReset(ctx context.Context, tokenHash string) (int64, error) {
	var uid int64
	const q = `UPDATE password_reset_tokens SET used_at = now()
		WHERE token_hash = $1 AND used_at IS NULL AND expires_at > now()
		RETURNING user_id`
	err := s.Pool.QueryRow(ctx, q, tokenHash).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return uid, err
}

// CreateInvite stores a pending user invitation (token hashed). invitedBy <= 0
// (API-key principals have no user row) is recorded as NULL.
func (s *Store) CreateInvite(ctx context.Context, tenantID *int64, email, name, role, tokenHash string, invitedBy int64, expires time.Time) error {
	var by *int64
	if invitedBy > 0 {
		by = &invitedBy
	}
	const q = `INSERT INTO user_invites (tenant_id, email, name, role, token_hash, invited_by, expires_at)
		VALUES ($1,$2,NULLIF($3,''),$4,$5,$6,$7)`
	_, err := s.Pool.Exec(ctx, q, tenantID, email, name, role, tokenHash, by, expires)
	return err
}

// InviteInfo is a pending invite's public detail (shown on the accept page).
type InviteInfo struct {
	Email string `json:"email"`
	Name  string `json:"name"`
	Role  string `json:"role"`
}

// GetInvite returns a valid (unaccepted, unexpired) invite's details.
func (s *Store) GetInvite(ctx context.Context, tokenHash string) (InviteInfo, error) {
	var i InviteInfo
	const q = `SELECT email, COALESCE(name,''), role FROM user_invites
		WHERE token_hash = $1 AND accepted_at IS NULL AND expires_at > now()`
	err := s.Pool.QueryRow(ctx, q, tokenHash).Scan(&i.Email, &i.Name, &i.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return i, ErrNotFound
	}
	return i, err
}

// AcceptInvite claims a valid invite (marking it accepted) and creates the user with
// the given display name + password hash. Returns the created user.
func (s *Store) AcceptInvite(ctx context.Context, tokenHash, name, passwordHash string) (*domain.User, error) {
	var tenantID *int64
	var email, role string
	const claim = `UPDATE user_invites SET accepted_at = now()
		WHERE token_hash = $1 AND accepted_at IS NULL AND expires_at > now()
		RETURNING tenant_id, email, role`
	if err := s.Pool.QueryRow(ctx, claim, tokenHash).Scan(&tenantID, &email, &role); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	displayName := name
	if displayName == "" {
		displayName = email
	}
	return s.CreateUser(ctx, tenantID, email, displayName, passwordHash, role)
}
