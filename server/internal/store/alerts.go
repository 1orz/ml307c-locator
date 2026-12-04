package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// CreateGeofenceAlert inserts a geofence enter/exit alert with a 60s dedup window.
// Returns the new alert id and whether it was actually created (false if suppressed).
func (s *Store) CreateGeofenceAlert(ctx context.Context, tenantID, deviceID, geofenceID int64, event, fenceName string, lat, lon float64) (int64, bool, error) {
	atype := "geofence_" + event
	dedup := fmt.Sprintf("gf:%d:%d:%s", geofenceID, deviceID, event)
	ctxJSON, _ := json.Marshal(map[string]string{"geofence": fenceName, "event": event})
	const q = `
		INSERT INTO alerts (tenant_id, device_id, type, severity, geofence_id, geom, context, dedup_key)
		SELECT $1, $2, $3, 'warning', $4, ST_SetSRID(ST_MakePoint($6,$5),4326), $7::jsonb, $8
		WHERE NOT EXISTS (
			SELECT 1 FROM alerts WHERE dedup_key = $8 AND ts > now() - interval '60 seconds'
		)
		RETURNING id`
	var id int64
	err := s.Pool.QueryRow(ctx, q, tenantID, deviceID, atype, geofenceID, lat, lon, string(ctxJSON), dedup).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// CreateMovementAlert raises an anti-theft "movement" alert for an armed device
// that is moving, with a 5-minute dedup window. Returns id + whether created.
func (s *Store) CreateMovementAlert(ctx context.Context, tenantID, deviceID int64, lat, lon, spd float64) (int64, bool, error) {
	dedup := fmt.Sprintf("theft:%d", deviceID)
	ctxJSON, _ := json.Marshal(map[string]float64{"spd": spd})
	const q = `
		INSERT INTO alerts (tenant_id, device_id, type, severity, geom, context, dedup_key)
		SELECT $1, $2, 'movement', 'critical', ST_SetSRID(ST_MakePoint($4,$3),4326), $5::jsonb, $6
		WHERE NOT EXISTS (
			SELECT 1 FROM alerts WHERE dedup_key = $6 AND ts > now() - interval '300 seconds'
		)
		RETURNING id`
	var id int64
	err := s.Pool.QueryRow(ctx, q, tenantID, deviceID, lat, lon, string(ctxJSON), dedup).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// CreateBatteryAlert raises a low-battery alert with a 6-hour dedup window (the
// crossing-into-low check upstream keeps it from repeating while low; this is a backstop).
func (s *Store) CreateBatteryAlert(ctx context.Context, tenantID, deviceID int64, pct int) (int64, bool, error) {
	dedup := fmt.Sprintf("lowbatt:%d", deviceID)
	ctxJSON, _ := json.Marshal(map[string]int{"battery": pct})
	const q = `
		INSERT INTO alerts (tenant_id, device_id, type, severity, context, dedup_key)
		SELECT $1, $2, 'low_battery', 'warning', $3::jsonb, $4
		WHERE NOT EXISTS (
			SELECT 1 FROM alerts WHERE dedup_key = $4 AND ts > now() - interval '6 hours'
		)
		RETURNING id`
	var id int64
	err := s.Pool.QueryRow(ctx, q, tenantID, deviceID, string(ctxJSON), dedup).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// CreateOfflineAlert raises a device-offline alert with a 1-hour dedup window.
func (s *Store) CreateOfflineAlert(ctx context.Context, tenantID, deviceID int64) (int64, bool, error) {
	dedup := fmt.Sprintf("offline:%d", deviceID)
	const q = `
		INSERT INTO alerts (tenant_id, device_id, type, severity, dedup_key)
		SELECT $1, $2, 'offline', 'warning', $3
		WHERE NOT EXISTS (
			SELECT 1 FROM alerts WHERE dedup_key = $3 AND ts > now() - interval '1 hour'
		)
		RETURNING id`
	var id int64
	err := s.Pool.QueryRow(ctx, q, tenantID, deviceID, dedup).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return id, true, nil
}

// ClearOfflineAlerts auto-acks a single device's open offline alerts — called when the
// device resumes contact, so a transient/false offline never leaves a stuck alert
// inflating the open count. Returns how many were cleared.
func (s *Store) ClearOfflineAlerts(ctx context.Context, deviceID int64) (int64, error) {
	const q = `UPDATE alerts SET state='ack', acked_at=now()
		WHERE device_id=$1 AND type='offline' AND state='open'`
	ct, err := s.Pool.Exec(ctx, q, deviceID)
	if err != nil {
		return 0, err
	}
	return ct.RowsAffected(), nil
}

// ResolveOnlineOfflineAlerts auto-acks open offline alerts for every device that is
// currently online — a self-healing net (run by the offline sweeper) so a device that
// recovered contact without a clean reconnect doesn't keep a stuck offline alert.
func (s *Store) ResolveOnlineOfflineAlerts(ctx context.Context) (int64, error) {
	const q = `UPDATE alerts a SET state='ack', acked_at=now()
		FROM devices d
		WHERE a.device_id = d.id AND a.type='offline' AND a.state='open' AND d.online = true`
	ct, err := s.Pool.Exec(ctx, q)
	if err != nil {
		return 0, err
	}
	return ct.RowsAffected(), nil
}

// ListAlerts returns recent alerts for the tenant scope (newest first).
func (s *Store) ListAlerts(ctx context.Context, tenantID *int64, limit int) ([]domain.Alert, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	const q = `
		SELECT a.id, a.type, a.severity, d.uuid::text, COALESCE(d.name, d.sn),
		       f.name, ST_Y(a.geom), ST_X(a.geom), a.ts, a.state,
		       COALESCE(u.name, u.email), a.note, a.snooze_until
		FROM alerts a
		JOIN devices d ON d.id = a.device_id
		LEFT JOIN geofences f ON f.id = a.geofence_id
		LEFT JOIN users u ON u.id = a.assignee_id
		WHERE ($1::bigint IS NULL OR a.tenant_id = $1)
		ORDER BY a.ts DESC
		LIMIT $2`
	rows, err := s.Pool.Query(ctx, q, tenantID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Alert
	for rows.Next() {
		var a domain.Alert
		if err := rows.Scan(&a.ID, &a.Type, &a.Severity, &a.DeviceUUID, &a.DeviceName,
			&a.Geofence, &a.Lat, &a.Lon, &a.TS, &a.State,
			&a.Assignee, &a.Note, &a.SnoozeUntil); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AlertUpdate carries optional alert-triage mutations. Nil fields are left unchanged;
// AssignSelf assigns to the given user id (0 = clear assignment when Assign is set).
type AlertUpdate struct {
	Note       *string
	SnoozeMin  *int   // minutes from now to snooze; 0 clears snooze
	Assign     bool   // whether to change the assignee
	AssigneeID *int64 // when Assign: nil clears, value sets
}

// UpdateAlert applies triage changes (assignee / note / snooze) within tenant scope.
func (s *Store) UpdateAlert(ctx context.Context, tenantID *int64, id int64, u AlertUpdate) error {
	const q = `UPDATE alerts SET
		note = CASE WHEN $3::text IS NULL THEN note ELSE NULLIF($3,'') END,
		snooze_until = CASE WHEN $4::int IS NULL THEN snooze_until
		               WHEN $4 <= 0 THEN NULL
		               ELSE now() + make_interval(mins => $4) END,
		assignee_id = CASE WHEN $5 THEN $6 ELSE assignee_id END
		WHERE id = $1 AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, id, tenantID, u.Note, u.SnoozeMin, u.Assign, u.AssigneeID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AckAlert marks an alert acknowledged within tenant scope.
func (s *Store) AckAlert(ctx context.Context, tenantID *int64, id int64) error {
	const q = `UPDATE alerts SET state = 'ack', acked_at = now()
		WHERE id = $1 AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, id, tenantID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AckOpenAlerts marks every open alert in the tenant scope as acknowledged — the
// 告警中心 "全部标记已处理" bulk action. Snoozed alerts are still open, so they are
// acked too. Returns how many were cleared.
func (s *Store) AckOpenAlerts(ctx context.Context, tenantID *int64) (int64, error) {
	const q = `UPDATE alerts SET state = 'ack', acked_at = now()
		WHERE state = 'open' AND ($1::bigint IS NULL OR tenant_id = $1)`
	ct, err := s.Pool.Exec(ctx, q, tenantID)
	if err != nil {
		return 0, err
	}
	return ct.RowsAffected(), nil
}

// CountOpenAlerts returns the number of unacknowledged alerts for the tenant scope.
func (s *Store) CountOpenAlerts(ctx context.Context, tenantID *int64) (int, error) {
	var n int
	const q = `SELECT count(*) FROM alerts WHERE state = 'open' AND ($1::bigint IS NULL OR tenant_id = $1)`
	err := s.Pool.QueryRow(ctx, q, tenantID).Scan(&n)
	return n, err
}
