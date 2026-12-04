package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// ErrNotFound is returned when a row does not exist (or is out of tenant scope).
var ErrNotFound = errors.New("not found")

// Credential carries everything needed to authenticate and build a principal.
type Credential struct {
	ID           int64
	UUID         string
	Email        string
	Name         string
	Role         string
	Status       string
	PasswordHash string
	TenantID     *int64
	TenantUUID   *string
}

// AuthByEmail looks up a user (with tenant uuid) by email for login.
func (s *Store) AuthByEmail(ctx context.Context, email string) (*Credential, error) {
	const q = `
		SELECT u.id, u.uuid::text, u.email, COALESCE(u.name,''), u.role, u.status,
		       u.password_hash, u.tenant_id, t.uuid::text
		FROM users u LEFT JOIN tenants t ON t.id = u.tenant_id
		WHERE u.email = $1`
	var c Credential
	err := s.Pool.QueryRow(ctx, q, email).Scan(
		&c.ID, &c.UUID, &c.Email, &c.Name, &c.Role, &c.Status,
		&c.PasswordHash, &c.TenantID, &c.TenantUUID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &c, nil
}

// CreateUser inserts a user. tenantID nil only for superadmin.
func (s *Store) CreateUser(ctx context.Context, tenantID *int64, email, name, hash, role string) (*domain.User, error) {
	const q = `
		INSERT INTO users (tenant_id, email, name, password_hash, role)
		VALUES ($1,$2,$3,$4,$5)
		RETURNING id, uuid::text, email, COALESCE(name,''), role, status, created_at`
	var u domain.User
	err := s.Pool.QueryRow(ctx, q, tenantID, email, name, hash, role).Scan(
		&u.ID, &u.UUID, &u.Email, &u.Name, &u.Role, &u.Status, &u.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

// ListUsers returns users; tenantID nil lists every tenant (superadmin only).
func (s *Store) ListUsers(ctx context.Context, tenantID *int64) ([]domain.User, error) {
	const q = `
		SELECT u.uuid::text, u.email, COALESCE(u.name,''), u.role, u.status, u.created_at, t.uuid::text
		FROM users u LEFT JOIN tenants t ON t.id = u.tenant_id
		WHERE ($1::bigint IS NULL OR u.tenant_id = $1)
		ORDER BY u.created_at DESC`
	rows, err := s.Pool.Query(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.User
	for rows.Next() {
		var u domain.User
		if err := rows.Scan(&u.UUID, &u.Email, &u.Name, &u.Role, &u.Status, &u.CreatedAt, &u.TenantUUID); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// DeleteUser removes a user by uuid, scoped to tenant when tenantID is non-nil.
func (s *Store) DeleteUser(ctx context.Context, tenantID *int64, uuid string) error {
	const q = `DELETE FROM users WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateUserSelf lets a user change their own display name and login email.
func (s *Store) UpdateUserSelf(ctx context.Context, id int64, name, email string) error {
	const q = `UPDATE users SET
		name  = COALESCE(NULLIF($2,''), name),
		email = COALESCE(NULLIF($3,''), email)
		WHERE id = $1`
	_, err := s.Pool.Exec(ctx, q, id, name, email)
	return err
}

// SetUserPasswordByID updates a user's password hash by internal id.
func (s *Store) SetUserPasswordByID(ctx context.Context, id int64, hash string) error {
	ct, err := s.Pool.Exec(ctx, `UPDATE users SET password_hash=$2 WHERE id=$1`, id, hash)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UserIDByUUID resolves a user uuid to its internal id within tenant scope.
func (s *Store) UserIDByUUID(ctx context.Context, tenantID *int64, uuid string) (int64, error) {
	var id int64
	const q = `SELECT id FROM users WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	err := s.Pool.QueryRow(ctx, q, uuid, tenantID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// AdminUpdateUser edits a user's name/email/role/status within tenant scope.
func (s *Store) AdminUpdateUser(ctx context.Context, tenantID *int64, uuid, name, email, role, status string) error {
	const q = `UPDATE users SET
		name   = COALESCE(NULLIF($3,''), name),
		email  = COALESCE(NULLIF($4,''), email),
		role   = COALESCE(NULLIF($5,''), role),
		status = COALESCE(NULLIF($6,''), status)
		WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID, name, email, role, status)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// CountSuperadmins returns the number of platform super admins.
func (s *Store) CountSuperadmins(ctx context.Context) (int, error) {
	var n int
	err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE role = 'superadmin'`).Scan(&n)
	return n, err
}
