package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// CreateTenant inserts a tenant with an optional plan + quotas (0 = unlimited).
func (s *Store) CreateTenant(ctx context.Context, name, plan string, maxDevices, maxUsers int) (*domain.Tenant, error) {
	const q = `INSERT INTO tenants (name, plan, max_devices, max_users)
		VALUES ($1, COALESCE(NULLIF($2,''),'standard'), $3, $4)
		RETURNING id, uuid::text, name, status, plan, max_devices, max_users, created_at`
	var t domain.Tenant
	err := s.Pool.QueryRow(ctx, q, name, plan, maxDevices, maxUsers).Scan(
		&t.ID, &t.UUID, &t.Name, &t.Status, &t.Plan, &t.MaxDevices, &t.MaxUsers, &t.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// ListTenants returns all tenants with live device/user counts (superadmin only).
func (s *Store) ListTenants(ctx context.Context) ([]domain.Tenant, error) {
	const q = `SELECT t.id, t.uuid::text, t.name, t.status, t.plan, t.max_devices, t.max_users,
		(SELECT count(*) FROM devices d WHERE d.tenant_id = t.id),
		(SELECT count(*) FROM users u WHERE u.tenant_id = t.id),
		t.created_at
		FROM tenants t ORDER BY t.created_at DESC`
	rows, err := s.Pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Tenant
	for rows.Next() {
		var t domain.Tenant
		if err := rows.Scan(&t.ID, &t.UUID, &t.Name, &t.Status, &t.Plan, &t.MaxDevices, &t.MaxUsers,
			&t.DeviceCount, &t.UserCount, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// QuotaExceeded reports whether adding one more of kind ("devices"|"users") would
// exceed the tenant's plan limit. Returns (false, 0) when unlimited or unknown kind.
func (s *Store) QuotaExceeded(ctx context.Context, tenantID int64, kind string) (bool, int, error) {
	var limitCol, countQ string
	switch kind {
	case "devices":
		limitCol, countQ = "max_devices", `SELECT count(*) FROM devices WHERE tenant_id = $1`
	case "users":
		limitCol, countQ = "max_users", `SELECT count(*) FROM users WHERE tenant_id = $1`
	default:
		return false, 0, nil
	}
	var limit int
	if err := s.Pool.QueryRow(ctx, `SELECT `+limitCol+` FROM tenants WHERE id = $1`, tenantID).Scan(&limit); err != nil {
		return false, 0, err
	}
	if limit <= 0 {
		return false, 0, nil // unlimited
	}
	var count int
	if err := s.Pool.QueryRow(ctx, countQ, tenantID).Scan(&count); err != nil {
		return false, 0, err
	}
	return count >= limit, limit, nil
}

// TenantIDByUUID resolves a tenant uuid to its internal id.
func (s *Store) TenantIDByUUID(ctx context.Context, uuid string) (int64, error) {
	var id int64
	err := s.Pool.QueryRow(ctx, `SELECT id FROM tenants WHERE uuid = $1::uuid`, uuid).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// UpdateTenant changes a tenant's name/status/plan and quotas. name/status/plan use
// COALESCE(NULLIF) to keep-on-empty; maxDevices/maxUsers are set directly (0=unlimited).
func (s *Store) UpdateTenant(ctx context.Context, uuid, name, status, plan string, maxDevices, maxUsers int) error {
	const q = `UPDATE tenants SET
		name = COALESCE(NULLIF($2,''), name),
		status = COALESCE(NULLIF($3,''), status),
		plan = COALESCE(NULLIF($4,''), plan),
		max_devices = $5,
		max_users = $6
		WHERE uuid = $1::uuid`
	ct, err := s.Pool.Exec(ctx, q, uuid, name, status, plan, maxDevices, maxUsers)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteTenant removes a tenant (fails if it still owns devices, by FK RESTRICT).
func (s *Store) DeleteTenant(ctx context.Context, uuid string) error {
	ct, err := s.Pool.Exec(ctx, `DELETE FROM tenants WHERE uuid = $1::uuid`, uuid)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
