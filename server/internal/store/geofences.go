package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// GeofenceInput is a validated create request (geometry in WGS-84).
type GeofenceInput struct {
	TenantID int64
	DeviceID *int64
	GroupID  *int64
	Name     string
	Trigger  string // enter | exit | both
	Kind     string // circle | polygon
	Center   *[2]float64
	RadiusM  *float64
	Polygon  [][2]float64
	DwellS   *int   // seconds inside required before an enter alert (nil/0 = immediate)
	Schedule []byte // JSON active-window schedule (nil = always active)
}

func polygonGeoJSON(ring [][2]float64) (string, error) {
	if len(ring) < 3 {
		return "", errors.New("polygon needs at least 3 points")
	}
	closed := ring
	if ring[0] != ring[len(ring)-1] {
		closed = append(append([][2]float64{}, ring...), ring[0])
	}
	coords := make([][]float64, len(closed))
	for i, p := range closed {
		coords[i] = []float64{p[0], p[1]}
	}
	b, err := json.Marshal(map[string]any{"type": "Polygon", "coordinates": [][][]float64{coords}})
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// CreateGeofence inserts a circle or polygon geofence.
func (s *Store) CreateGeofence(ctx context.Context, in GeofenceInput) (*domain.Geofence, error) {
	var uuid string
	var enabled bool
	var sched any
	if len(in.Schedule) > 0 {
		sched = in.Schedule
	}
	if in.Kind == "circle" {
		if in.Center == nil || in.RadiusM == nil {
			return nil, errors.New("circle needs center and radius")
		}
		const q = `
			INSERT INTO geofences (tenant_id, device_id, group_id, name, kind, trigger, center, radius_m, dwell_s, schedule)
			VALUES ($1,$2,$3,$4,'circle',$5, ST_SetSRID(ST_MakePoint($6,$7),4326), $8, $9, $10)
			RETURNING uuid::text, enabled`
		if err := s.Pool.QueryRow(ctx, q, in.TenantID, in.DeviceID, in.GroupID, in.Name, in.Trigger,
			in.Center[0], in.Center[1], *in.RadiusM, in.DwellS, sched).Scan(&uuid, &enabled); err != nil {
			return nil, err
		}
	} else {
		gj, err := polygonGeoJSON(in.Polygon)
		if err != nil {
			return nil, err
		}
		const q = `
			INSERT INTO geofences (tenant_id, device_id, group_id, name, kind, trigger, geom, dwell_s, schedule)
			VALUES ($1,$2,$3,$4,'polygon',$5, ST_SetSRID(ST_GeomFromGeoJSON($6),4326), $7, $8)
			RETURNING uuid::text, enabled`
		if err := s.Pool.QueryRow(ctx, q, in.TenantID, in.DeviceID, in.GroupID, in.Name, in.Trigger, gj,
			in.DwellS, sched).Scan(&uuid, &enabled); err != nil {
			return nil, err
		}
	}
	g := &domain.Geofence{
		UUID: uuid, Name: in.Name, Kind: in.Kind, Trigger: in.Trigger, Enabled: enabled,
		Center: in.Center, RadiusM: in.RadiusM, Polygon: in.Polygon, DwellS: in.DwellS, Schedule: in.Schedule,
	}
	switch {
	case in.DeviceID != nil:
		g.Scope = "device"
	case in.GroupID != nil:
		g.Scope = "group"
	default:
		g.Scope = "tenant"
	}
	return g, nil
}

const geofenceSelect = `
	SELECT f.uuid::text, f.name, f.kind, f.trigger, f.enabled,
	  CASE WHEN f.device_id IS NOT NULL THEN 'device'
	       WHEN f.group_id IS NOT NULL THEN 'group' ELSE 'tenant' END,
	  dv.uuid::text, gr.uuid::text,
	  ST_X(f.center), ST_Y(f.center), f.radius_m,
	  CASE WHEN f.kind = 'polygon' THEN ST_AsGeoJSON(f.geom) ELSE NULL END,
	  f.dwell_s, f.schedule, f.created_at
	FROM geofences f
	LEFT JOIN devices dv ON dv.id = f.device_id
	LEFT JOIN device_groups gr ON gr.id = f.group_id`

func scanGeofences(rows pgx.Rows) ([]domain.Geofence, error) {
	defer rows.Close()
	var out []domain.Geofence
	for rows.Next() {
		var g domain.Geofence
		var cx, cy, radius *float64
		var polyJSON *string
		if err := rows.Scan(&g.UUID, &g.Name, &g.Kind, &g.Trigger, &g.Enabled, &g.Scope,
			&g.DeviceUUID, &g.GroupUUID, &cx, &cy, &radius, &polyJSON, &g.DwellS, &g.Schedule, &g.CreatedAt); err != nil {
			return nil, err
		}
		if g.Kind == "circle" && cx != nil && cy != nil {
			g.Center = &[2]float64{*cx, *cy}
			g.RadiusM = radius
		}
		if g.Kind == "polygon" && polyJSON != nil {
			g.Polygon = parsePolygon(*polyJSON)
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

func parsePolygon(js string) [][2]float64 {
	var geo struct {
		Coordinates [][][]float64 `json:"coordinates"`
	}
	if json.Unmarshal([]byte(js), &geo) != nil || len(geo.Coordinates) == 0 {
		return nil
	}
	ring := geo.Coordinates[0]
	out := make([][2]float64, 0, len(ring))
	for _, p := range ring {
		if len(p) >= 2 {
			out = append(out, [2]float64{p[0], p[1]})
		}
	}
	return out
}

// ListGeofences returns all geofences for the tenant scope (management view).
func (s *Store) ListGeofences(ctx context.Context, tenantID *int64) ([]domain.Geofence, error) {
	q := geofenceSelect + `
		WHERE ($1::bigint IS NULL OR f.tenant_id = $1)
		ORDER BY f.created_at DESC`
	rows, err := s.Pool.Query(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}
	return scanGeofences(rows)
}

// GeofencesForDevice returns fences applicable to a device: its own, its group's,
// and tenant-wide fences. Used to show a selected device's zones on the map.
func (s *Store) GeofencesForDevice(ctx context.Context, tenantID *int64, deviceUUID string) ([]domain.Geofence, error) {
	id, err := s.deviceIDByUUID(ctx, tenantID, deviceUUID)
	if err != nil {
		return nil, err
	}
	q := geofenceSelect + `
		WHERE f.tenant_id = (SELECT tenant_id FROM devices WHERE id = $1)
		  AND ( f.device_id = $1
		        OR (f.group_id IS NOT NULL AND f.group_id = (SELECT group_id FROM devices WHERE id = $1))
		        OR (f.device_id IS NULL AND f.group_id IS NULL) )
		ORDER BY f.created_at DESC`
	rows, err := s.Pool.Query(ctx, q, id)
	if err != nil {
		return nil, err
	}
	return scanGeofences(rows)
}

// DeleteGeofence removes a geofence.
func (s *Store) DeleteGeofence(ctx context.Context, tenantID *int64, uuid string) error {
	const q = `DELETE FROM geofences WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetGeofenceEnabled toggles a geofence.
func (s *Store) SetGeofenceEnabled(ctx context.Context, tenantID *int64, uuid string, enabled bool) error {
	const q = `UPDATE geofences SET enabled = $3 WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID, enabled)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// GeofenceEval is one fence's membership state for a device at a fix point.
type GeofenceEval struct {
	ID           int64
	Name         string
	Trigger      string
	InsideRaw    bool
	NearBoundary bool
	PrevInside   *bool  // nil when no prior state row exists
	DwellS       *int   // require inside this many seconds before an enter alert
	Schedule     []byte // JSON active-window schedule (nil = always active)
	Since        *time.Time
	Alerted      bool // enter alert already fired for the current inside session
}

// ApplicableGeofences computes, for a device's fix, every applicable fence's
// raw membership + near-boundary flag + previous committed state (ingest path).
func (s *Store) ApplicableGeofences(ctx context.Context, deviceID, tenantID int64, lat, lon float64) ([]GeofenceEval, error) {
	const q = `
		WITH pt AS (
			SELECT ST_SetSRID(ST_MakePoint($3,$2),4326) AS g,
			       ST_SetSRID(ST_MakePoint($3,$2),4326)::geography AS gg
		)
		SELECT f.id, f.name, f.trigger,
		  CASE WHEN f.kind = 'circle'
		       THEN ST_Distance(f.center::geography, pt.gg) <= f.radius_m
		       ELSE ST_Contains(f.geom, pt.g) END AS inside_raw,
		  CASE WHEN f.kind = 'circle'
		       THEN abs(ST_Distance(f.center::geography, pt.gg) - f.radius_m) <= f.hysteresis_m
		       ELSE ST_DWithin(ST_Boundary(f.geom)::geography, pt.gg, f.hysteresis_m) END AS near_boundary,
		  s.inside AS prev_inside, f.dwell_s, f.schedule, s.since, COALESCE(s.alerted, false)
		FROM geofences f
		CROSS JOIN pt
		LEFT JOIN geofence_state s ON s.geofence_id = f.id AND s.device_id = $1
		WHERE f.tenant_id = $4 AND f.enabled
		  AND ( f.device_id = $1
		        OR (f.group_id IS NOT NULL AND f.group_id = (SELECT group_id FROM devices WHERE id = $1))
		        OR (f.device_id IS NULL AND f.group_id IS NULL) )`
	rows, err := s.Pool.Query(ctx, q, deviceID, lat, lon, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []GeofenceEval
	for rows.Next() {
		var e GeofenceEval
		if err := rows.Scan(&e.ID, &e.Name, &e.Trigger, &e.InsideRaw, &e.NearBoundary, &e.PrevInside,
			&e.DwellS, &e.Schedule, &e.Since, &e.Alerted); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// SaveGeofenceState upserts the committed inside/outside state for (fence, device).
// On a state change it resets `since` and clears `alerted` (new dwell session).
func (s *Store) SaveGeofenceState(ctx context.Context, geofenceID, deviceID int64, inside bool) error {
	const q = `
		INSERT INTO geofence_state (geofence_id, device_id, inside, since, alerted)
		VALUES ($1,$2,$3, now(), false)
		ON CONFLICT (geofence_id, device_id) DO UPDATE
		SET inside = $3,
		    since = CASE WHEN geofence_state.inside <> $3 THEN now() ELSE geofence_state.since END,
		    alerted = CASE WHEN geofence_state.inside <> $3 THEN false ELSE geofence_state.alerted END`
	_, err := s.Pool.Exec(ctx, q, geofenceID, deviceID, inside)
	return err
}

// MarkGeofenceAlerted flags that the dwell (enter) alert has fired for the current
// inside session, so it isn't repeated on subsequent fixes.
func (s *Store) MarkGeofenceAlerted(ctx context.Context, geofenceID, deviceID int64) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE geofence_state SET alerted = true WHERE geofence_id = $1 AND device_id = $2`, geofenceID, deviceID)
	return err
}
