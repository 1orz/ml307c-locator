package store

import (
	"context"
	"time"

	"github.com/ml307c/locsrv/internal/domain"
)

// InsertLbsLookup records one 基站/WiFi positioning operation (success or failure).
func (s *Store) InsertLbsLookup(ctx context.Context, deviceID int64, src string, ok bool,
	lat, lon *float64, radius *int, scanAt *time.Time, errStr string) error {
	const q = `
		INSERT INTO lbs_lookups (device_id, src, ok, lat, lon, radius, scan_at, err)
		VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,''))`
	_, err := s.Pool.Exec(ctx, q, deviceID, src, ok, lat, lon, radius, scanAt, errStr)
	return err
}

// ListLbsLookups returns the positioning operations for a device, most recent
// first. since/until (both optional; nil = unbounded) filter by created_at, so the
// history playback can query the 基站/WiFi fixes recorded during a chosen window.
func (s *Store) ListLbsLookups(ctx context.Context, deviceID int64, since, until *time.Time, limit int) ([]domain.LbsLookup, error) {
	if limit <= 0 {
		limit = 50
	}
	const q = `SELECT id, src, ok, lat, lon, radius, scan_at, COALESCE(err,''), created_at
		FROM lbs_lookups
		WHERE device_id=$1
		  AND ($2::timestamptz IS NULL OR created_at >= $2)
		  AND ($3::timestamptz IS NULL OR created_at < $3)
		ORDER BY created_at DESC LIMIT $4`
	rows, err := s.Pool.Query(ctx, q, deviceID, since, until, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.LbsLookup
	for rows.Next() {
		var l domain.LbsLookup
		if err := rows.Scan(&l.ID, &l.Src, &l.OK, &l.Lat, &l.Lon, &l.Radius, &l.ScanAt, &l.Err, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// LatestLbsBySrc returns the most recent SUCCESSFUL lookup per source (cell/wifi)
// for a device — the per-source current position used to draw the map overlays.
func (s *Store) LatestLbsBySrc(ctx context.Context, deviceID int64) ([]domain.LbsLookup, error) {
	const q = `SELECT DISTINCT ON (src) id, src, ok, lat, lon, radius, scan_at, COALESCE(err,''), created_at
		FROM lbs_lookups
		WHERE device_id=$1 AND ok = true AND lat IS NOT NULL AND lon IS NOT NULL
		ORDER BY src, created_at DESC`
	rows, err := s.Pool.Query(ctx, q, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.LbsLookup
	for rows.Next() {
		var l domain.LbsLookup
		if err := rows.Scan(&l.ID, &l.Src, &l.OK, &l.Lat, &l.Lon, &l.Radius, &l.ScanAt, &l.Err, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}
