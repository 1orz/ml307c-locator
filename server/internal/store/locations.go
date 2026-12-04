package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Snapshot is the latest known telemetry for a device (for the map info bubble).
type Snapshot struct {
	TS       int64
	Fix      string
	Lat      float64
	Lon      float64
	Alt      float64
	Spd      float64
	Cog      float64
	Sat      int
	Hdop     float64
	Online   bool
	Battery  *int
	LastSeen *int64 // unix seconds of last contact (ANY message), nil if unknown
}

// LatestSnapshot returns the most recent location row joined with live device state.
func (s *Store) LatestSnapshot(ctx context.Context, deviceID int64) (*Snapshot, error) {
	// Fix reflects the device's CURRENT GNSS state (d.last_fix_type, refreshed by both
	// location and status reports incl. "none"), not just the last location's fix — so
	// a device that's online but has lost its fix shows "no fix" promptly.
	const q = `SELECT extract(epoch FROM l.ts)::bigint, COALESCE(d.last_fix_type, l.fix::text),
		ST_Y(l.geom::geometry), ST_X(l.geom::geometry),
		COALESCE(l.alt,0), COALESCE(l.spd,0), COALESCE(l.cog,0), COALESCE(l.sat,0), COALESCE(l.hdop,0),
		d.online, d.last_battery, extract(epoch FROM d.last_seen_at)::bigint
		FROM locations l JOIN devices d ON d.id = l.device_id
		WHERE l.device_id = $1 ORDER BY l.ts DESC LIMIT 1`
	var sn Snapshot
	err := s.Pool.QueryRow(ctx, q, deviceID).Scan(
		&sn.TS, &sn.Fix, &sn.Lat, &sn.Lon, &sn.Alt, &sn.Spd, &sn.Cog, &sn.Sat, &sn.Hdop, &sn.Online, &sn.Battery, &sn.LastSeen)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return &sn, nil
}

// Fix is a single decoded location report ready for insertion.
type Fix struct {
	DeviceID int64
	TenantID int64
	TS       time.Time
	Fix      string // "2d" | "3d"
	Lat      float64
	Lon      float64
	Alt      float64
	Spd      float64
	Cog      float64
	Sat      int
	Hdop     float64
	Ag       bool
}

// InsertFix persists a location point (idempotent on device_id+ts).
func (s *Store) InsertFix(ctx context.Context, f Fix) error {
	const q = `
		INSERT INTO locations (device_id, tenant_id, ts, fix, geom, alt, spd, cog, sat, hdop, ag)
		VALUES ($1,$2,$3,$4, ST_SetSRID(ST_MakePoint($6,$5),4326)::geography, $7,$8,$9,$10,$11,$12)
		ON CONFLICT (device_id, ts) DO NOTHING`
	_, err := s.Pool.Exec(ctx, q, f.DeviceID, f.TenantID, f.TS, f.Fix,
		f.Lat, f.Lon, f.Alt, f.Spd, f.Cog, f.Sat, f.Hdop, f.Ag)
	return err
}

// TelemetryInfo is the subset of the latest raw telemetry surfaced to the API
// (extracted from the JSONB payload the firmware publishes on the telemetry topic).
type TelemetryInfo struct {
	Uptime *int64 // seconds since boot
	FW     string
	ICCID  string // SIM card identity
	IMSI   string
	MSISDN string // SIM phone number (often empty on CN IoT cards)
	PM     *int   // current power mode reported by firmware: 0=P0 追踪 1=P1 2=P2 3=P3 (nil if not reported)
	NWK    *int64 // next-wake UTC epoch reported by firmware while sleeping (0/nil if P0/none)
	LPM    *int64 // cumulative count of hardware low-power entries (+MLPMENTER) — proof of real sleep
}

// LatestTelemetry returns selected fields from the device's most recent telemetry.
func (s *Store) LatestTelemetry(ctx context.Context, deviceID int64) (info TelemetryInfo, found bool, err error) {
	const q = `SELECT (cell->>'uptime')::bigint, COALESCE(cell->>'fw',''),
		COALESCE(cell->>'iccid',''), COALESCE(cell->>'imsi',''), COALESCE(cell->>'msisdn',''),
		(cell->>'pm')::int, (cell->>'nwk')::bigint, (cell->>'lpm')::bigint
		FROM telemetry WHERE device_id=$1 ORDER BY ts DESC LIMIT 1`
	err = s.Pool.QueryRow(ctx, q, deviceID).Scan(&info.Uptime, &info.FW, &info.ICCID, &info.IMSI, &info.MSISDN, &info.PM, &info.NWK, &info.LPM)
	if errors.Is(err, pgx.ErrNoRows) {
		return TelemetryInfo{}, false, nil
	}
	if err != nil {
		return TelemetryInfo{}, false, err
	}
	return info, true, nil
}

// WokeAfterLastTelemetry reports whether a `wake` command was acknowledged by the
// device more recently than its latest telemetry sample. When true, the device has
// woken since it last reported its power mode, so a still-"sleeping" telemetry pm is
// stale and should be treated as awake — this avoids rejecting locate/commands for up
// to one telemetry cycle after a manual wake is confirmed (the "唤醒不及时" gap).
func (s *Store) WokeAfterLastTelemetry(ctx context.Context, deviceID int64) (bool, error) {
	const q = `SELECT EXISTS (
		SELECT 1 FROM commands
		WHERE device_id=$1 AND cmd='wake' AND status='acked' AND acked_at IS NOT NULL
		  AND acked_at > COALESCE(
		      (SELECT ts FROM telemetry WHERE device_id=$1 ORDER BY ts DESC LIMIT 1),
		      'epoch'::timestamptz))`
	var woke bool
	err := s.Pool.QueryRow(ctx, q, deviceID).Scan(&woke)
	return woke, err
}

// InsertTelemetry stores a hardware/telemetry sample as raw JSON context.
func (s *Store) InsertTelemetry(ctx context.Context, deviceID, tenantID int64, ts time.Time, battery *int, raw []byte) error {
	const q = `
		INSERT INTO telemetry (device_id, tenant_id, ts, battery, cell)
		VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (device_id, ts) DO NOTHING`
	_, err := s.Pool.Exec(ctx, q, deviceID, tenantID, ts, battery, raw)
	return err
}
