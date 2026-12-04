package store

import "context"

// scopePredicate is appended to device queries (alias d) to enforce per-device
// grants: when $n (the scope user id) is NULL the row passes; otherwise it passes
// only if the device is granted to that user, or the user has no grants at all.
const scopePredicate = ` AND ($%d::bigint IS NULL
	OR EXISTS (SELECT 1 FROM user_device_grants g WHERE g.user_id = $%d AND g.device_id = d.id)
	OR NOT EXISTS (SELECT 1 FROM user_device_grants g WHERE g.user_id = $%d))`

// CanAccessDevice reports whether a device (by uuid) is visible to the caller given
// tenant scope and per-device grants. scopeUID nil = unrestricted (superadmin).
func (s *Store) CanAccessDevice(ctx context.Context, tenantID *int64, scopeUID *int64, uuid string) (bool, error) {
	const q = `SELECT EXISTS (
		SELECT 1 FROM devices d
		WHERE d.uuid = $1::uuid
		  AND ($2::bigint IS NULL OR d.tenant_id = $2)
		  AND ($3::bigint IS NULL
		       OR EXISTS (SELECT 1 FROM user_device_grants g WHERE g.user_id = $3 AND g.device_id = d.id)
		       OR NOT EXISTS (SELECT 1 FROM user_device_grants g WHERE g.user_id = $3)))`
	var ok bool
	err := s.Pool.QueryRow(ctx, q, uuid, tenantID, scopeUID).Scan(&ok)
	return ok, err
}

// ListUserDeviceGrants returns the device uuids explicitly granted to a user.
func (s *Store) ListUserDeviceGrants(ctx context.Context, userID int64) ([]string, error) {
	const q = `SELECT d.uuid::text FROM user_device_grants g JOIN devices d ON d.id = g.device_id
		WHERE g.user_id = $1 ORDER BY d.uuid`
	rows, err := s.Pool.Query(ctx, q, userID)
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

// SetUserDeviceGrants replaces a user's device grants with the given device uuids
// (resolved within tenant scope). An empty list clears all grants (= unrestricted).
func (s *Store) SetUserDeviceGrants(ctx context.Context, userID int64, tenantID *int64, deviceUUIDs []string) error {
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `DELETE FROM user_device_grants WHERE user_id = $1`, userID); err != nil {
		return err
	}
	if len(deviceUUIDs) > 0 {
		const ins = `INSERT INTO user_device_grants (user_id, device_id)
			SELECT $1, d.id FROM devices d
			WHERE d.uuid = ANY($2::uuid[]) AND ($3::bigint IS NULL OR d.tenant_id = $3)
			ON CONFLICT DO NOTHING`
		if _, err := tx.Exec(ctx, ins, userID, deviceUUIDs, tenantID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
