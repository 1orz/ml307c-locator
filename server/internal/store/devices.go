package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// DeviceRef is the minimal device identity resolved from an MQTT topic SN.
type DeviceRef struct {
	ID       int64
	TenantID int64
	UUID     string
	SN       string
}

// CreateDevice registers a new tracker. groupID is optional.
func (s *Store) CreateDevice(ctx context.Context, tenantID int64, groupID *int64, sn, name, imei, scenario string) (*domain.Device, error) {
	const q = `
		INSERT INTO devices (tenant_id, group_id, sn, name, imei, scenario)
		VALUES ($1,$2,$3,NULLIF($4,''),NULLIF($5,''),NULLIF($6,''))
		RETURNING id, uuid::text, sn, COALESCE(name,''), COALESCE(imei,''),
		          COALESCE(scenario,''), status, online, armed, created_at`
	var d domain.Device
	err := s.Pool.QueryRow(ctx, q, tenantID, groupID, sn, name, imei, scenario).Scan(
		&d.ID, &d.UUID, &d.SN, &d.Name, &d.IMEI, &d.Scenario, &d.Status, &d.Online, &d.Armed, &d.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &d, nil
}

func scanDevice(row pgx.Row) (*domain.Device, error) {
	var d domain.Device
	var lat, lon *float64
	err := row.Scan(&d.UUID, &d.TenantUUID, &d.GroupUUID, &d.GroupName, &d.SN, &d.Name, &d.IMEI, &d.ICCID, &d.Scenario,
		&d.Status, &d.Online, &d.Armed, &d.LastSeenAt, &d.LastFixTS, &lat, &lon,
		&d.LastFixType, &d.LastBattery, &d.CreatedAt,
		&d.Owner, &d.Contact, &d.Plate, &d.Driver, &d.Icon, &d.Note, &d.SimExpiry,
		&d.Model, &d.TopicBase, &d.SeedEnabled)
	if err != nil {
		return nil, err
	}
	d.LastLat, d.LastLon = lat, lon
	return &d, nil
}

const deviceCols = `
	d.uuid::text, t.uuid::text, g.uuid::text, g.name, d.sn, COALESCE(d.name,''), COALESCE(d.imei,''), COALESCE(d.iccid,''),
	COALESCE(d.scenario,''), d.status, d.online, d.armed, d.last_seen_at, d.last_fix_ts,
	ST_Y(d.last_fix_geom::geometry), ST_X(d.last_fix_geom::geometry),
	d.last_fix_type, d.last_battery, d.created_at,
	d.owner, d.contact, d.plate, d.driver, d.icon, d.note, to_char(d.sim_expiry,'YYYY-MM-DD'),
	COALESCE(d.model,''), COALESCE(d.topic_base,''), COALESCE(d.seed_enabled, true)`

const deviceFrom = `
	FROM devices d
	JOIN tenants t ON t.id = d.tenant_id
	LEFT JOIN device_groups g ON g.id = d.group_id`

// ListDevices returns devices; tenantID nil lists all (superadmin). scopeUID applies
// per-device grants (nil = unrestricted).
func (s *Store) ListDevices(ctx context.Context, tenantID, scopeUID *int64) ([]domain.Device, error) {
	q := `SELECT ` + deviceCols + deviceFrom + `
		WHERE ($1::bigint IS NULL OR d.tenant_id = $1)` + fmt.Sprintf(scopePredicate, 2, 2, 2) + `
		ORDER BY d.created_at DESC`
	rows, err := s.Pool.Query(ctx, q, tenantID, scopeUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// ListDevicesPaged returns a filtered/sorted page of devices plus the total count
// (for server-side grids). q matches name/sn/imei/iccid; online/group are optional filters.
func (s *Store) ListDevicesPaged(ctx context.Context, tenantID, scopeUID *int64, q string, online *bool, groupUUID, sortBy, dir string, limit, offset int) ([]domain.Device, int, error) {
	args := []any{tenantID}
	where := "($1::bigint IS NULL OR d.tenant_id = $1)"
	if q != "" {
		args = append(args, "%"+q+"%")
		where += fmt.Sprintf(" AND (d.name ILIKE $%d OR d.sn ILIKE $%d OR COALESCE(d.imei,'') ILIKE $%d OR COALESCE(d.iccid,'') ILIKE $%d)", len(args), len(args), len(args), len(args))
	}
	if online != nil {
		args = append(args, *online)
		where += fmt.Sprintf(" AND d.online = $%d", len(args))
	}
	if groupUUID != "" {
		args = append(args, groupUUID)
		where += fmt.Sprintf(" AND g.uuid = $%d::uuid", len(args))
	}
	args = append(args, scopeUID)
	where += fmt.Sprintf(scopePredicate, len(args), len(args), len(args))

	var total int
	if err := s.Pool.QueryRow(ctx, "SELECT count(*) "+deviceFrom+" WHERE "+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	orderCol := "d.created_at"
	switch sortBy {
	case "name":
		orderCol = "COALESCE(d.name, d.sn)"
	case "sn":
		orderCol = "d.sn"
	case "imei":
		orderCol = "d.imei"
	case "iccid":
		orderCol = "d.iccid"
	case "online":
		orderCol = "d.online"
	case "last_fix_ts":
		orderCol = "d.last_fix_ts"
	case "last_battery":
		orderCol = "d.last_battery"
	}
	order := "DESC"
	if strings.EqualFold(dir, "asc") {
		order = "ASC"
	}
	if limit <= 0 || limit > 200 {
		limit = 25
	}
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	listQ := "SELECT " + deviceCols + deviceFrom + " WHERE " + where +
		" ORDER BY " + orderCol + " " + order + " NULLS LAST" +
		fmt.Sprintf(" LIMIT $%d OFFSET $%d", len(args)-1, len(args))
	rows, err := s.Pool.Query(ctx, listQ, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var out []domain.Device
	for rows.Next() {
		d, err := scanDevice(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *d)
	}
	return out, total, rows.Err()
}

// GetDevice returns a single device by uuid, scoped to tenant when non-nil.
func (s *Store) GetDevice(ctx context.Context, tenantID *int64, uuid string) (*domain.Device, error) {
	q := `SELECT ` + deviceCols + deviceFrom + `
		WHERE d.uuid = $1::uuid AND ($2::bigint IS NULL OR d.tenant_id = $2)`
	d, err := scanDevice(s.Pool.QueryRow(ctx, q, uuid, tenantID))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return d, err
}

// deviceIDByUUID resolves uuid -> internal id within tenant scope.
func (s *Store) deviceIDByUUID(ctx context.Context, tenantID *int64, uuid string) (int64, error) {
	var id int64
	const q = `SELECT id FROM devices WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	err := s.Pool.QueryRow(ctx, q, uuid, tenantID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return id, err
}

// DeviceUpdate carries the mutable device fields for UpdateDevice. Metadata pointers
// nil = clear the field; empty strings on name/scenario/imei keep the existing value.
type DeviceUpdate struct {
	Name      string
	Scenario  string
	IMEI      string
	GroupID   *int64
	Owner     *string
	Contact   *string
	Plate     *string
	Driver    *string
	Icon      *string
	Note      *string
	SimExpiry *string // "YYYY-MM-DD" or nil
}

// UpdateDevice patches mutable device fields, group assignment and business metadata.
func (s *Store) UpdateDevice(ctx context.Context, tenantID *int64, uuid string, u DeviceUpdate) error {
	const q = `UPDATE devices SET
		name = COALESCE(NULLIF($3,''), name),
		scenario = COALESCE(NULLIF($4,''), scenario),
		imei = NULLIF($5,''),
		group_id = $6,
		owner = $7, contact = $8, plate = $9, driver = $10, icon = $11, note = $12,
		sim_expiry = NULLIF($13,'')::date
		WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	var sim string
	if u.SimExpiry != nil {
		sim = *u.SimExpiry
	}
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID, u.Name, u.Scenario, u.IMEI, u.GroupID,
		u.Owner, u.Contact, u.Plate, u.Driver, u.Icon, u.Note, sim)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetCurrentFix updates the device's current GNSS fix type ("none"|"2d"|"3d"),
// reported on every status cycle. The last position/timestamp are left untouched —
// this only affects how "current fix" is displayed.
func (s *Store) SetCurrentFix(ctx context.Context, deviceID int64, fix string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE devices SET last_fix_type = NULLIF($2,'') WHERE id = $1`, deviceID, fix)
	return err
}

// IsArmed reports whether a device is armed (anti-theft).
func (s *Store) IsArmed(ctx context.Context, deviceID int64) (bool, error) {
	var armed bool
	err := s.Pool.QueryRow(ctx, `SELECT armed FROM devices WHERE id=$1`, deviceID).Scan(&armed)
	return armed, err
}

// SetArmed toggles anti-theft arming for a device.
func (s *Store) SetArmed(ctx context.Context, tenantID *int64, uuid string, armed bool) error {
	const q = `UPDATE devices SET armed = $3 WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID, armed)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteDevice removes a device.
func (s *Store) DeleteDevice(ctx context.Context, tenantID *int64, uuid string) error {
	const q = `DELETE FROM devices WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeviceBySN resolves an MQTT SN to its id+tenant (used by the ingest pipeline).
func (s *Store) DeviceBySN(ctx context.Context, sn string) (DeviceRef, error) {
	var r DeviceRef
	err := s.Pool.QueryRow(ctx, `SELECT id, tenant_id, uuid::text, sn FROM devices WHERE sn = $1`, sn).
		Scan(&r.ID, &r.TenantID, &r.UUID, &r.SN)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// DeviceRefByUUID resolves a device's internal ref from its public UUID.
func (s *Store) DeviceRefByUUID(ctx context.Context, uuid string) (DeviceRef, error) {
	var r DeviceRef
	err := s.Pool.QueryRow(ctx, `SELECT id, tenant_id, uuid::text, sn FROM devices WHERE uuid = $1`, uuid).
		Scan(&r.ID, &r.TenantID, &r.UUID, &r.SN)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// SetIMEIIfEmpty records the IMEI reported in telemetry, without overwriting a
// value an operator set manually.
func (s *Store) SetIMEIIfEmpty(ctx context.Context, deviceID int64, imei string) error {
	if imei == "" {
		return nil
	}
	_, err := s.Pool.Exec(ctx,
		`UPDATE devices SET imei = $2 WHERE id = $1 AND (imei IS NULL OR imei = '')`,
		deviceID, imei)
	return err
}

// SetICCID records the SIM ICCID reported in telemetry. Unlike the IMEI (bound to the
// device, operator-editable), the ICCID follows whichever SIM card is inserted, so it
// tracks the latest report instead of being write-once.
func (s *Store) SetICCID(ctx context.Context, deviceID int64, iccid string) error {
	if iccid == "" {
		return nil
	}
	_, err := s.Pool.Exec(ctx,
		`UPDATE devices SET iccid = $2 WHERE id = $1 AND COALESCE(iccid,'') <> $2`,
		deviceID, iccid)
	return err
}

// UpdateLastFix denormalises the latest position onto the device row for fast map reads.
func (s *Store) UpdateLastFix(ctx context.Context, deviceID int64, ts time.Time, lat, lon float64, fixType string) error {
	const q = `UPDATE devices SET
		last_fix_ts = $2,
		last_fix_geom = ST_SetSRID(ST_MakePoint($4,$3),4326)::geography,
		last_fix_type = $5, online = true, last_seen_at = now()
		WHERE id = $1`
	_, err := s.Pool.Exec(ctx, q, deviceID, ts, lat, lon, fixType)
	return err
}

// SetOnline updates the device online flag (from status/LWT messages).
func (s *Store) SetOnline(ctx context.Context, deviceID int64, online bool) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE devices SET online=$2, last_seen_at=now() WHERE id=$1`, deviceID, online)
	return err
}

// MarkSeen refreshes device liveness on ANY inbound message: it bumps last_seen_at
// and marks the device online. Without this, a device whose only regular uplink is
// telemetry (no GNSS fix, and presence fires only on connect) would keep talking to
// us yet be falsely flipped offline by the stale-offline sweeper. Presence/LWT stays
// authoritative for going offline; the sweeper still catches genuinely silent deaths.
func (s *Store) MarkSeen(ctx context.Context, deviceID int64) error {
	_, err := s.Pool.Exec(ctx,
		`UPDATE devices SET last_seen_at=now(), online=true WHERE id=$1`, deviceID)
	return err
}

// SetTopicBase records the MQTT cluster a device currently publishes under, so
// downlink commands are addressed to the right prefix. Only updates on change.
func (s *Store) SetTopicBase(ctx context.Context, deviceID int64, base string) error {
	if base == "" {
		return nil
	}
	_, err := s.Pool.Exec(ctx,
		`UPDATE devices SET topic_base=$2 WHERE id=$1 AND COALESCE(topic_base,'') <> $2`, deviceID, base)
	return err
}

// TopicBaseBySN resolves a device's current topic base by SN ("" if unknown/unset),
// used by the publisher to route commands to migrated devices.
func (s *Store) TopicBaseBySN(ctx context.Context, sn string) (string, error) {
	var base string
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(topic_base,'') FROM devices WHERE sn=$1`, sn).Scan(&base)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return base, err
}

// SeedEnabledBySN reports whether server-side AGNSS seed injection is on for a device
// (default true if unknown), used by ingest to gate seed pushes.
func (s *Store) SeedEnabledBySN(ctx context.Context, sn string) (bool, error) {
	var en bool
	err := s.Pool.QueryRow(ctx, `SELECT COALESCE(seed_enabled, true) FROM devices WHERE sn=$1`, sn).Scan(&en)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return en, err
}

// SetSeedEnabled toggles server-side AGNSS seed (reference-location) injection for a device.
func (s *Store) SetSeedEnabled(ctx context.Context, tenantID *int64, uuid string, enabled bool) error {
	ct, err := s.Pool.Exec(ctx,
		`UPDATE devices SET seed_enabled=$3 WHERE uuid=$1::uuid AND ($2::bigint IS NULL OR tenant_id=$2)`,
		uuid, tenantID, enabled)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetDeviceModel sets a device's variant model (e.g. ML307A-GSLN), which gates OTA.
func (s *Store) SetDeviceModel(ctx context.Context, tenantID *int64, uuid, model string) error {
	ct, err := s.Pool.Exec(ctx,
		`UPDATE devices SET model=NULLIF($3,'') WHERE uuid=$1::uuid AND ($2::bigint IS NULL OR tenant_id=$2)`,
		uuid, tenantID, model)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SetOnlineReturningPrev updates the online flag and returns the previous value so
// callers can act on online<->offline transitions (e.g. offline alerts). existed is
// false when the device row is missing.
func (s *Store) SetOnlineReturningPrev(ctx context.Context, deviceID int64, online bool) (prev bool, existed bool, err error) {
	const q = `WITH old AS (SELECT online FROM devices WHERE id=$1)
		UPDATE devices SET online=$2, last_seen_at=now() WHERE id=$1
		RETURNING (SELECT online FROM old)`
	err = s.Pool.QueryRow(ctx, q, deviceID, online).Scan(&prev)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	if err != nil {
		return false, false, err
	}
	return prev, true, nil
}

// SetLastBatteryReturningPrev denormalises the latest battery percentage onto the
// device row and returns the previous value (nil if unknown), for low-battery
// crossing detection.
func (s *Store) SetLastBatteryReturningPrev(ctx context.Context, deviceID int64, pct int) (*int, error) {
	const q = `WITH old AS (SELECT last_battery FROM devices WHERE id=$1)
		UPDATE devices SET last_battery=$2 WHERE id=$1
		RETURNING (SELECT last_battery FROM old)`
	var prev *int
	err := s.Pool.QueryRow(ctx, q, deviceID, pct).Scan(&prev)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return prev, err
}

// OfflineTransition identifies a device that just went online->offline.
type OfflineTransition struct {
	ID       int64
	TenantID int64
	UUID     string
	SN       string
}

// MarkStaleOffline flips online devices with no contact for olderThan to offline,
// returning only the rows that actually transitioned (so callers alert once).
func (s *Store) MarkStaleOffline(ctx context.Context, olderThan time.Duration) ([]OfflineTransition, error) {
	const q = `UPDATE devices SET online=false
		WHERE online=true AND last_seen_at IS NOT NULL
		  AND last_seen_at < now() - make_interval(secs => $1)
		RETURNING id, tenant_id, uuid::text, sn`
	rows, err := s.Pool.Query(ctx, q, olderThan.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OfflineTransition
	for rows.Next() {
		var t OfflineTransition
		if err := rows.Scan(&t.ID, &t.TenantID, &t.UUID, &t.SN); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeviceStats is a fleet-health summary for the KPI console.
type DeviceStats struct {
	Total, Online, Offline, LowBattery, Armed int
}

// DeviceSummary counts devices by health dimension within tenant scope.
func (s *Store) DeviceSummary(ctx context.Context, tenantID, scopeUID *int64, lowBattPct int) (DeviceStats, error) {
	q := `SELECT count(*)::int,
		count(*) FILTER (WHERE d.online)::int,
		count(*) FILTER (WHERE NOT d.online)::int,
		count(*) FILTER (WHERE d.last_battery IS NOT NULL AND d.last_battery <= $2)::int,
		count(*) FILTER (WHERE d.armed)::int
		FROM devices d WHERE ($1::bigint IS NULL OR d.tenant_id = $1)` + fmt.Sprintf(scopePredicate, 3, 3, 3)
	var st DeviceStats
	err := s.Pool.QueryRow(ctx, q, tenantID, lowBattPct, scopeUID).Scan(
		&st.Total, &st.Online, &st.Offline, &st.LowBattery, &st.Armed)
	return st, err
}

// FirmwareVersions aggregates each device's latest reported fw (from telemetry)
// into a version -> device-count distribution, within tenant scope.
func (s *Store) FirmwareVersions(ctx context.Context, tenantID *int64) ([]domain.FirmwareVersion, error) {
	const q = `
		SELECT fw, count(*)::int FROM (
			SELECT DISTINCT ON (te.device_id) COALESCE(NULLIF(te.cell->>'fw',''), '未知') AS fw
			FROM telemetry te JOIN devices d ON d.id = te.device_id
			WHERE ($1::bigint IS NULL OR d.tenant_id = $1)
			ORDER BY te.device_id, te.ts DESC
		) x
		GROUP BY fw
		ORDER BY count(*) DESC, fw`
	rows, err := s.Pool.Query(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.FirmwareVersion
	for rows.Next() {
		var v domain.FirmwareVersion
		if err := rows.Scan(&v.Version, &v.Count); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Positions returns the last known position of every device with a fix (map bootstrap).
func (s *Store) Positions(ctx context.Context, tenantID, scopeUID *int64) ([]domain.Position, error) {
	q := `
		SELECT d.uuid::text, d.sn, COALESCE(d.name,''),
		       ST_Y(d.last_fix_geom::geometry), ST_X(d.last_fix_geom::geometry),
		       d.last_fix_ts, d.online, COALESCE(d.last_fix_type,''), d.last_battery
		FROM devices d
		WHERE d.last_fix_geom IS NOT NULL AND ($1::bigint IS NULL OR d.tenant_id = $1)` +
		fmt.Sprintf(scopePredicate, 2, 2, 2)
	rows, err := s.Pool.Query(ctx, q, tenantID, scopeUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Position
	for rows.Next() {
		var p domain.Position
		if err := rows.Scan(&p.DeviceUUID, &p.SN, &p.Name, &p.Lat, &p.Lon, &p.TS,
			&p.Online, &p.FixType, &p.Battery); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Nearest returns devices within radiusM of (lat,lon), closest first (PostGIS KNN).
func (s *Store) Nearest(ctx context.Context, tenantID, scopeUID *int64, lat, lon, radiusM float64, limit int) ([]domain.NearbyDevice, error) {
	q := `
		WITH p AS (SELECT ST_SetSRID(ST_MakePoint($2,$1),4326)::geography AS g)
		SELECT d.uuid::text, d.sn, COALESCE(d.name,''),
		       ST_Distance(d.last_fix_geom, p.g) AS dist,
		       ST_Y(d.last_fix_geom::geometry), ST_X(d.last_fix_geom::geometry), d.online
		FROM devices d, p
		WHERE d.last_fix_geom IS NOT NULL
		  AND ($5::bigint IS NULL OR d.tenant_id = $5)
		  AND ST_DWithin(d.last_fix_geom, p.g, $3)` + fmt.Sprintf(scopePredicate, 6, 6, 6) + `
		ORDER BY d.last_fix_geom <-> p.g
		LIMIT $4`
	rows, err := s.Pool.Query(ctx, q, lat, lon, radiusM, limit, tenantID, scopeUID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.NearbyDevice
	for rows.Next() {
		var n domain.NearbyDevice
		if err := rows.Scan(&n.DeviceUUID, &n.SN, &n.Name, &n.DistanceM, &n.Lat, &n.Lon, &n.Online); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Track returns a device trajectory in [from,to]. agg selects the source view.
func (s *Store) Track(ctx context.Context, tenantID *int64, uuid string, from, to time.Time, agg string) ([]domain.TrackPoint, error) {
	id, err := s.deviceIDByUUID(ctx, tenantID, uuid)
	if err != nil {
		return nil, err
	}
	// The 1m aggregate only carries position/speed/heading; raw points additionally
	// expose altitude, satellites, HDOP and fix type for the replay info panel.
	if agg == "1m" {
		const q = `SELECT extract(epoch FROM bucket)::bigint,
		            ST_Y(geom::geometry), ST_X(geom::geometry),
		            COALESCE(spd,0), COALESCE(cog,0)
		     FROM locations_1m WHERE device_id=$1 AND bucket BETWEEN $2 AND $3
		     ORDER BY bucket`
		rows, err := s.Pool.Query(ctx, q, id, from, to)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []domain.TrackPoint
		for rows.Next() {
			var tp domain.TrackPoint
			if err := rows.Scan(&tp.TS, &tp.Lat, &tp.Lon, &tp.Spd, &tp.Cog); err != nil {
				return nil, err
			}
			out = append(out, tp)
		}
		return out, rows.Err()
	}

	const q = `SELECT extract(epoch FROM ts)::bigint,
	            ST_Y(geom::geometry), ST_X(geom::geometry),
	            COALESCE(spd,0), COALESCE(cog,0),
	            COALESCE(alt,0), COALESCE(sat,0), COALESCE(hdop,0), COALESCE(fix::text,'')
	     FROM locations WHERE device_id=$1 AND ts BETWEEN $2 AND $3
	     ORDER BY ts`
	rows, err := s.Pool.Query(ctx, q, id, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.TrackPoint
	for rows.Next() {
		var tp domain.TrackPoint
		if err := rows.Scan(&tp.TS, &tp.Lat, &tp.Lon, &tp.Spd, &tp.Cog,
			&tp.Alt, &tp.Sat, &tp.Hdop, &tp.Fix); err != nil {
			return nil, err
		}
		out = append(out, tp)
	}
	return out, rows.Err()
}
