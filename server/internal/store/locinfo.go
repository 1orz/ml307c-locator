package store

import (
	"context"

	"github.com/ml307c/locsrv/internal/domain"
)

// UpsertLocinfo stores the latest auxiliary-positioning detail for (device, src).
func (s *Store) UpsertLocinfo(ctx context.Context, deviceID int64, src string, ts int64, payload []byte) error {
	const q = `
		INSERT INTO device_locinfo (device_id, src, ts, payload, received_at)
		VALUES ($1,$2,$3,$4, now())
		ON CONFLICT (device_id, src) DO UPDATE
		SET ts = $3, payload = $4, received_at = now()`
	_, err := s.Pool.Exec(ctx, q, deviceID, src, ts, payload)
	return err
}

// ListLocinfo returns the latest cell/wifi detail for a device.
func (s *Store) ListLocinfo(ctx context.Context, deviceID int64) ([]domain.Locinfo, error) {
	const q = `SELECT src, ts, payload, received_at FROM device_locinfo WHERE device_id=$1 ORDER BY received_at DESC`
	rows, err := s.Pool.Query(ctx, q, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Locinfo
	for rows.Next() {
		var l domain.Locinfo
		var pl []byte
		if err := rows.Scan(&l.Src, &l.TS, &pl, &l.ReceivedAt); err != nil {
			return nil, err
		}
		l.Payload = pl
		out = append(out, l)
	}
	return out, rows.Err()
}
