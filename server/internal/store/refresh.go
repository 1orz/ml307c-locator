package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// StoreRefresh persists a hashed refresh token.
func (s *Store) StoreRefresh(ctx context.Context, userID int64, hash string, expires time.Time) error {
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO refresh_tokens (user_id, token_hash, expires_at) VALUES ($1,$2,$3)`,
		userID, hash, expires)
	return err
}

// ConsumeRefresh validates a refresh token hash and returns its user id.
// The token is single-use: it is revoked atomically on success (rotation).
func (s *Store) ConsumeRefresh(ctx context.Context, hash string) (int64, error) {
	const q = `
		UPDATE refresh_tokens SET revoked_at = now()
		WHERE token_hash = $1 AND revoked_at IS NULL AND expires_at > now()
		RETURNING user_id`
	var uid int64
	err := s.Pool.QueryRow(ctx, q, hash).Scan(&uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return uid, err
}

// RevokeRefresh marks a refresh token revoked (logout).
func (s *Store) RevokeRefresh(ctx context.Context, hash string) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE refresh_tokens SET revoked_at = now() WHERE token_hash = $1`, hash)
	return err
}

// RevokeAllRefreshByUser revokes every active refresh token of a user, forcing
// re-login once the short-lived access token lapses. Used when an account is
// disabled or its role changes so the change takes effect promptly.
func (s *Store) RevokeAllRefreshByUser(ctx context.Context, userID int64) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE refresh_tokens SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, userID)
	return err
}

// CredentialByID loads a user (with tenant uuid) by internal id, for token refresh.
func (s *Store) CredentialByID(ctx context.Context, id int64) (*Credential, error) {
	const q = `
		SELECT u.id, u.uuid::text, u.email, COALESCE(u.name,''), u.role, u.status,
		       u.password_hash, u.tenant_id, t.uuid::text
		FROM users u LEFT JOIN tenants t ON t.id = u.tenant_id
		WHERE u.id = $1`
	var c Credential
	err := s.Pool.QueryRow(ctx, q, id).Scan(
		&c.ID, &c.UUID, &c.Email, &c.Name, &c.Role, &c.Status,
		&c.PasswordHash, &c.TenantID, &c.TenantUUID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &c, err
}
