package store

import (
	"context"

	"github.com/ml307c/locsrv/internal/domain"
)

// RecordDiscovery upserts an unregistered SN seen on the broker (status untouched,
// so an 'ignored' entry stays ignored and won't resurface).
func (s *Store) RecordDiscovery(ctx context.Context, sn, topic string, lat, lon *float64) error {
	const q = `
		INSERT INTO discovered_devices (sn, last_topic, last_lat, last_lon)
		VALUES ($1,$2,$3,$4)
		ON CONFLICT (sn) DO UPDATE SET
		  last_seen  = now(),
		  msg_count  = discovered_devices.msg_count + 1,
		  last_topic = $2,
		  last_lat   = COALESCE($3, discovered_devices.last_lat),
		  last_lon   = COALESCE($4, discovered_devices.last_lon)`
	_, err := s.Pool.Exec(ctx, q, sn, topic, lat, lon)
	return err
}

// ListDiscovered returns pending (unconfirmed) discovered devices.
func (s *Store) ListDiscovered(ctx context.Context) ([]domain.Discovered, error) {
	const q = `
		SELECT sn, first_seen, last_seen, msg_count, COALESCE(last_topic,''), last_lat, last_lon
		FROM discovered_devices WHERE status = 'pending' ORDER BY last_seen DESC`
	rows, err := s.Pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Discovered
	for rows.Next() {
		var d domain.Discovered
		if err := rows.Scan(&d.SN, &d.FirstSeen, &d.LastSeen, &d.MsgCount, &d.LastTopic, &d.Lat, &d.Lon); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// IgnoreDiscovered marks a discovered SN as ignored so it stops showing up.
func (s *Store) IgnoreDiscovered(ctx context.Context, sn string) error {
	ct, err := s.Pool.Exec(ctx, `UPDATE discovered_devices SET status='ignored' WHERE sn=$1`, sn)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteDiscovered removes a discovered row (used once it's confirmed into a device).
func (s *Store) DeleteDiscovered(ctx context.Context, sn string) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM discovered_devices WHERE sn=$1`, sn)
	return err
}
