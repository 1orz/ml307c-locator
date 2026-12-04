package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// CreateShare records a share link for a device (tenant_id derived from the device).
func (s *Store) CreateShare(ctx context.Context, deviceID int64, token string, expiresAt time.Time, createdBy int64) error {
	const q = `INSERT INTO share_links (token, device_id, tenant_id, expires_at, created_by)
		SELECT $1, $2, d.tenant_id, $3, NULLIF($4,0) FROM devices d WHERE d.id = $2`
	ct, err := s.Pool.Exec(ctx, q, token, deviceID, expiresAt, createdBy)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListSharesForDevice returns a device's active (unrevoked, unexpired) share links.
func (s *Store) ListSharesForDevice(ctx context.Context, deviceID int64) ([]domain.ShareLink, error) {
	const q = `SELECT token, expires_at, created_at FROM share_links
		WHERE device_id = $1 AND NOT revoked AND expires_at > now()
		ORDER BY created_at DESC`
	rows, err := s.Pool.Query(ctx, q, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ShareLink
	for rows.Next() {
		var sl domain.ShareLink
		if err := rows.Scan(&sl.Token, &sl.ExpiresAt, &sl.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, sl)
	}
	return out, rows.Err()
}

// RevokeShare revokes a share token within tenant scope.
func (s *Store) RevokeShare(ctx context.Context, tenantID *int64, token string) error {
	const q = `UPDATE share_links SET revoked = true
		WHERE token = $1 AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, token, tenantID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ShareTarget resolves a valid (unrevoked, unexpired) token to its device id + name.
func (s *Store) ShareTarget(ctx context.Context, token string) (int64, string, bool, error) {
	const q = `SELECT s.device_id, COALESCE(d.name, d.sn)
		FROM share_links s JOIN devices d ON d.id = s.device_id
		WHERE s.token = $1 AND NOT s.revoked AND s.expires_at > now()`
	var id int64
	var name string
	err := s.Pool.QueryRow(ctx, q, token).Scan(&id, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, "", false, nil
	}
	if err != nil {
		return 0, "", false, err
	}
	return id, name, true, nil
}
