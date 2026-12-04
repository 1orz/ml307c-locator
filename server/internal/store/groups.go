package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// CreateGroup creates a device group within a tenant, optionally nested under a
// parent group (parentUUID nil = top level). The parent must be in the same tenant.
func (s *Store) CreateGroup(ctx context.Context, tenantID int64, name string, parentUUID *string) (*domain.Group, error) {
	const q = `INSERT INTO device_groups (tenant_id, name, parent_id)
		VALUES ($1, $2, (SELECT id FROM device_groups WHERE uuid = $3::uuid AND tenant_id = $1))
		RETURNING id, uuid::text, name, created_at`
	var g domain.Group
	err := s.Pool.QueryRow(ctx, q, tenantID, name, parentUUID).Scan(&g.ID, &g.UUID, &g.Name, &g.CreatedAt)
	if err != nil {
		return nil, err
	}
	g.ParentID = parentUUID
	return &g, nil
}

// UpdateGroup renames and/or re-parents a group. name "" keeps the name; parentUUID
// nil clears the parent (top level), a value sets it. Rejects self-parenting.
func (s *Store) UpdateGroup(ctx context.Context, tenantID *int64, uuid, name string, parentUUID *string) error {
	if parentUUID != nil && *parentUUID == uuid {
		return errors.New("group cannot be its own parent")
	}
	const q = `UPDATE device_groups g SET
		name = COALESCE(NULLIF($3,''), g.name),
		parent_id = (SELECT p.id FROM device_groups p
		             WHERE p.uuid = $4::uuid AND p.tenant_id = g.tenant_id)
		WHERE g.uuid = $1::uuid AND ($2::bigint IS NULL OR g.tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID, name, parentUUID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListGroups returns groups with device counts and parent uuid; tenantID nil = all.
func (s *Store) ListGroups(ctx context.Context, tenantID *int64) ([]domain.Group, error) {
	const q = `
		SELECT g.uuid::text, g.name, p.uuid::text, g.created_at,
		       (SELECT count(*) FROM devices d WHERE d.group_id = g.id)
		FROM device_groups g
		LEFT JOIN device_groups p ON p.id = g.parent_id
		WHERE ($1::bigint IS NULL OR g.tenant_id = $1)
		ORDER BY g.name`
	rows, err := s.Pool.Query(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Group
	for rows.Next() {
		var g domain.Group
		if err := rows.Scan(&g.UUID, &g.Name, &g.ParentID, &g.CreatedAt, &g.DeviceCount); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GroupIDByUUID resolves a group uuid to its internal id within tenant scope.
func (s *Store) GroupIDByUUID(ctx context.Context, tenantID *int64, uuid string) (int64, error) {
	var id int64
	const q = `SELECT id FROM device_groups WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	err := s.Pool.QueryRow(ctx, q, uuid, tenantID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// DeviceUUIDsInGroup returns the device uuids belonging to a group within tenant scope.
func (s *Store) DeviceUUIDsInGroup(ctx context.Context, tenantID *int64, groupUUID string) ([]string, error) {
	const q = `SELECT d.uuid::text FROM devices d
		JOIN device_groups g ON g.id = d.group_id
		WHERE g.uuid = $1::uuid AND ($2::bigint IS NULL OR d.tenant_id = $2)
		ORDER BY d.created_at`
	rows, err := s.Pool.Query(ctx, q, groupUUID, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if err := rows.Scan(&u); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// DeleteGroup removes a group (devices keep existing, group_id set null by FK).
func (s *Store) DeleteGroup(ctx context.Context, tenantID *int64, uuid string) error {
	const q = `DELETE FROM device_groups WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
