package store

import (
	"context"

	"github.com/ml307c/locsrv/internal/domain"
)

// InsertAudit records one mutating operation. Best-effort; callers ignore the error.
func (s *Store) InsertAudit(ctx context.Context, tenantID *int64, actorID int64, method, path string, status int, ip string) error {
	var actor *int64
	if actorID > 0 {
		actor = &actorID
	}
	_, err := s.Pool.Exec(ctx,
		`INSERT INTO audit_logs (tenant_id, actor_id, method, path, status, ip)
		 VALUES ($1,$2,$3,$4,$5,NULLIF($6,''))`,
		tenantID, actor, method, path, status, ip)
	return err
}

// ListAudit returns recent audit entries (newest first) within tenant scope, with
// the acting user's display name/email resolved.
func (s *Store) ListAudit(ctx context.Context, tenantID *int64, limit int) ([]domain.AuditLog, error) {
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	const q = `SELECT a.id, COALESCE(NULLIF(u.name,''), u.email, ''), a.method, a.path, a.status, COALESCE(a.ip,''), a.ts
		FROM audit_logs a LEFT JOIN users u ON u.id = a.actor_id
		WHERE ($1::bigint IS NULL OR a.tenant_id = $1)
		ORDER BY a.ts DESC LIMIT $2`
	rows, err := s.Pool.Query(ctx, q, tenantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.AuditLog
	for rows.Next() {
		var a domain.AuditLog
		if err := rows.Scan(&a.ID, &a.Actor, &a.Method, &a.Path, &a.Status, &a.IP, &a.TS); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
