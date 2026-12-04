package store

import "context"

// PushTarget is the crypto material needed to send one Web Push message.
type PushTarget struct {
	ID       int64
	Endpoint string
	P256dh   string
	Auth     string
}

// UpsertPushSub registers (or refreshes) a browser push subscription for a user.
// Keyed on the endpoint so re-subscribing the same browser updates in place.
func (s *Store) UpsertPushSub(ctx context.Context, userID int64, tenantID *int64, endpoint, p256dh, auth, ua string) error {
	const q = `INSERT INTO push_subscriptions (user_id, tenant_id, endpoint, p256dh, auth, ua)
		VALUES ($1,$2,$3,$4,$5,NULLIF($6,''))
		ON CONFLICT (endpoint) DO UPDATE SET
		  user_id = $1, tenant_id = $2, p256dh = $4, auth = $5, ua = NULLIF($6,''),
		  fail_count = 0`
	_, err := s.Pool.Exec(ctx, q, userID, tenantID, endpoint, p256dh, auth, ua)
	return err
}

// DeletePushSub removes a subscription owned by the user (unsubscribe).
func (s *Store) DeletePushSub(ctx context.Context, userID int64, endpoint string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE user_id = $1 AND endpoint = $2`, userID, endpoint)
	return err
}

// DeletePushSubByEndpoint prunes a dead subscription (push service returned 404/410).
func (s *Store) DeletePushSubByEndpoint(ctx context.Context, endpoint string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM push_subscriptions WHERE endpoint = $1`, endpoint)
	return err
}

// PushSubsForTenant lists all push subscriptions belonging to a tenant's users.
func (s *Store) PushSubsForTenant(ctx context.Context, tenantID int64) ([]PushTarget, error) {
	const q = `SELECT id, endpoint, p256dh, auth FROM push_subscriptions WHERE tenant_id = $1`
	rows, err := s.Pool.Query(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushTarget
	for rows.Next() {
		var t PushTarget
		if err := rows.Scan(&t.ID, &t.Endpoint, &t.P256dh, &t.Auth); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// PushSubsForUser lists a single user's subscriptions (used for test sends).
func (s *Store) PushSubsForUser(ctx context.Context, userID int64) ([]PushTarget, error) {
	const q = `SELECT id, endpoint, p256dh, auth FROM push_subscriptions WHERE user_id = $1`
	rows, err := s.Pool.Query(ctx, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PushTarget
	for rows.Next() {
		var t PushTarget
		if err := rows.Scan(&t.ID, &t.Endpoint, &t.P256dh, &t.Auth); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}
