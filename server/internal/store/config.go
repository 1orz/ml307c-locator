package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// DeviceConfig mirrors the device's loc/status/move/agnss settings plus the
// power-save policy (pm profile + RTC wake period / sleep window).
type DeviceConfig struct {
	TS     int64 `json:"ts"`
	Loc    *int  `json:"loc,omitempty"`
	Status *int  `json:"status,omitempty"`
	Move   *bool `json:"move,omitempty"`
	Agnss  *int  `json:"agnss,omitempty"`
	PM     *int  `json:"pm,omitempty"`   // 省电策略 0=常连 1=占空比 2=时段
	Wake   *int  `json:"wake,omitempty"` // 占空比唤醒周期(s)
	W0     *int  `json:"w0,omitempty"`   // 时段休眠起(分钟/日)
	W1     *int  `json:"w1,omitempty"`   // 时段休眠止(分钟/日)
	Log    *int  `json:"log,omitempty"`  // 串口日志总开关 1=输出 0=静默
}

// ConfigState bundles desired and reported config for drift comparison.
type ConfigState struct {
	Desired  *DeviceConfig `json:"desired"`
	Reported *DeviceConfig `json:"reported"`
}

// UpsertDesired writes the server-intended config (monotonic ts owned by caller).
func (s *Store) UpsertDesired(ctx context.Context, deviceID int64, c DeviceConfig) error {
	const q = `
		INSERT INTO device_config_desired (device_id, ts, loc, status, move, agnss, pm, wake, w0, w1, log, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11, now())
		ON CONFLICT (device_id) DO UPDATE SET
		  ts=$2, loc=$3, status=$4, move=$5, agnss=$6, pm=$7, wake=$8, w0=$9, w1=$10, log=$11, updated_at=now()`
	_, err := s.Pool.Exec(ctx, q, deviceID, c.TS, c.Loc, c.Status, c.Move, c.Agnss, c.PM, c.Wake, c.W0, c.W1, c.Log)
	return err
}

// UpsertReported writes the device-reported applied config (ingest path).
func (s *Store) UpsertReported(ctx context.Context, deviceID int64, c DeviceConfig) error {
	const q = `
		INSERT INTO device_config_reported (device_id, ts, loc, status, move, agnss, pm, wake, w0, w1, log, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11, now())
		ON CONFLICT (device_id) DO UPDATE SET
		  ts=$2, loc=$3, status=$4, move=$5, agnss=$6, pm=$7, wake=$8, w0=$9, w1=$10, log=$11, updated_at=now()`
	_, err := s.Pool.Exec(ctx, q, deviceID, c.TS, c.Loc, c.Status, c.Move, c.Agnss, c.PM, c.Wake, c.W0, c.W1, c.Log)
	return err
}

// DesiredTS returns the current desired ts (0 if none) for monotonic stamping.
func (s *Store) DesiredTS(ctx context.Context, deviceID int64) (int64, error) {
	var ts int64
	err := s.Pool.QueryRow(ctx, `SELECT ts FROM device_config_desired WHERE device_id=$1`, deviceID).Scan(&ts)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return ts, err
}

// GetConfig returns desired+reported for a device uuid within tenant scope.
func (s *Store) GetConfig(ctx context.Context, tenantID *int64, uuid string) (*ConfigState, error) {
	id, err := s.deviceIDByUUID(ctx, tenantID, uuid)
	if err != nil {
		return nil, err
	}
	st := &ConfigState{}
	st.Desired = s.readConfig(ctx, `device_config_desired`, id)
	st.Reported = s.readConfig(ctx, `device_config_reported`, id)
	return st, nil
}

func (s *Store) readConfig(ctx context.Context, table string, deviceID int64) *DeviceConfig {
	q := `SELECT ts, loc, status, move, agnss, pm, wake, w0, w1, log FROM ` + table + ` WHERE device_id=$1`
	var c DeviceConfig
	err := s.Pool.QueryRow(ctx, q, deviceID).Scan(&c.TS, &c.Loc, &c.Status, &c.Move, &c.Agnss,
		&c.PM, &c.Wake, &c.W0, &c.W1, &c.Log)
	if err != nil {
		return nil
	}
	return &c
}

// InsertCommand records an outgoing command and returns its id.
func (s *Store) InsertCommand(ctx context.Context, deviceID int64, cmd string, payload []byte) (int64, error) {
	var id int64
	const q = `INSERT INTO commands (device_id, cmd, payload) VALUES ($1,$2,$3) RETURNING id`
	err := s.Pool.QueryRow(ctx, q, deviceID, cmd, payload).Scan(&id)
	return id, err
}

// ListCommands returns recent commands for a device (newest first).
func (s *Store) ListCommands(ctx context.Context, deviceID int64, limit int) ([]domain.Command, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	const q = `SELECT id, cmd, status, sent_at, acked_at, ack_payload
		FROM commands WHERE device_id=$1 ORDER BY id DESC LIMIT $2`
	rows, err := s.Pool.Query(ctx, q, deviceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.Command
	for rows.Next() {
		var c domain.Command
		var ack []byte
		if err := rows.Scan(&c.ID, &c.Cmd, &c.Status, &c.SentAt, &c.AckedAt, &ack); err != nil {
			return nil, err
		}
		c.AckPayload = ack
		out = append(out, c)
	}
	return out, rows.Err()
}

// ExpireStaleCommands marks 'sent' commands unacked for longer than olderThan as
// 'timeout', so the UI can distinguish "delivered but never confirmed" (e.g. the
// device was offline) from a genuine ack. Returns the number expired.
func (s *Store) ExpireStaleCommands(ctx context.Context, olderThan time.Duration) (int64, error) {
	const q = `UPDATE commands SET status='timeout'
		WHERE status='sent' AND sent_at < now() - make_interval(secs => $1)`
	ct, err := s.Pool.Exec(ctx, q, olderThan.Seconds())
	if err != nil {
		return 0, err
	}
	return ct.RowsAffected(), nil
}

// ResolveCommandAck marks the most recent pending command of the given name acked/failed.
//
// A device may ack a command more than once: OTA first acks {"stage":"start"} (ok=true,
// → 'acked'), then later reports a download/verify failure (ok=false) asynchronously. So a
// failure ack is allowed to override a recently-'acked' command too, otherwise the async
// FOTA failure would be lost (a still-'acked' row can't be matched by a 'sent'-only filter).
// A success ack only resolves a still-'sent' command, so it never re-opens a failed one.
// matchStatuses is a fixed literal (not user input) — no injection risk.
func (s *Store) ResolveCommandAck(ctx context.Context, deviceID int64, cmd string, ok bool, ackPayload []byte) error {
	status := "acked"
	// Include 'timeout': a slow command (OTA download/verify) is swept to 'timeout' after
	// CommandTimeout, but its real ack still arrives later — allow that ack to resolve the
	// timed-out command instead of being silently dropped. 'failed' stays excluded so a
	// success ack can never re-open a failed command.
	matchStatuses := "('sent','timeout')"
	if !ok {
		status = "failed"
		matchStatuses = "('sent','acked','timeout')"
	}
	q := `UPDATE commands SET status=$3, acked_at=now(), ack_payload=$4
		WHERE id = (SELECT id FROM commands WHERE device_id=$1 AND cmd=$2 AND status IN ` + matchStatuses + `
		ORDER BY id DESC LIMIT 1)`
	_, err := s.Pool.Exec(ctx, q, deviceID, cmd, status, ackPayload)
	return err
}

// UpdateCommandProgress records the latest progress payload on the newest still-open
// (status='sent') command of this cmd WITHOUT resolving it — for multi-stage acks like
// OTA (begin / download % / upgrade), so an intermediate report doesn't prematurely mark
// the command acked or failed. No matching 'sent' command → no-op.
func (s *Store) UpdateCommandProgress(ctx context.Context, deviceID int64, cmd string, ackPayload []byte) error {
	// Also match a command already swept to 'timeout' and re-open it to 'sent' so a later
	// terminal ack (ResolveCommandAck) can still land — otherwise a long OTA whose progress
	// arrives after the timeout sweep is stuck forever. Bump sent_at on re-open too, so the
	// next ExpireStaleCommands sweep grants a fresh timeout window instead of immediately
	// re-timing-out a still-progressing OTA (avoids UI status flapping).
	const q = `UPDATE commands
		SET ack_payload=$3,
			status  = CASE WHEN status='timeout' THEN 'sent' ELSE status  END,
			sent_at = CASE WHEN status='timeout' THEN now()  ELSE sent_at END
		WHERE id = (SELECT id FROM commands WHERE device_id=$1 AND cmd=$2 AND status IN ('sent','timeout')
			ORDER BY id DESC LIMIT 1)`
	_, err := s.Pool.Exec(ctx, q, deviceID, cmd, ackPayload)
	return err
}

// InsertConfigPush logs a config push (status pending until the device confirms).
func (s *Store) InsertConfigPush(ctx context.Context, deviceID, ts int64, payload []byte) error {
	const q = `INSERT INTO config_pushes (device_id, ts, payload) VALUES ($1,$2,$3)`
	_, err := s.Pool.Exec(ctx, q, deviceID, ts, payload)
	return err
}

// ConfirmConfigPushes marks pending pushes confirmed once the device's reported
// applied_ts catches up to them.
func (s *Store) ConfirmConfigPushes(ctx context.Context, deviceID, reportedTS int64) error {
	const q = `UPDATE config_pushes SET status='confirmed', confirmed_at=now()
		WHERE device_id=$1 AND status='pending' AND ts <= $2`
	_, err := s.Pool.Exec(ctx, q, deviceID, reportedTS)
	return err
}

// ListConfigPushes returns recent config pushes for a device (newest first).
func (s *Store) ListConfigPushes(ctx context.Context, deviceID int64, limit int) ([]domain.ConfigPush, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	const q = `SELECT id, ts, payload, status, pushed_at, confirmed_at
		FROM config_pushes WHERE device_id=$1 ORDER BY ts DESC LIMIT $2`
	rows, err := s.Pool.Query(ctx, q, deviceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ConfigPush
	for rows.Next() {
		var c domain.ConfigPush
		var pl []byte
		if err := rows.Scan(&c.ID, &c.TS, &pl, &c.Status, &c.PushedAt, &c.ConfirmedAt); err != nil {
			return nil, err
		}
		c.Payload = pl
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeviceIDByUUID exposes uuid->id resolution for handlers that need the internal id.
func (s *Store) DeviceIDByUUID(ctx context.Context, tenantID *int64, uuid string) (int64, error) {
	return s.deviceIDByUUID(ctx, tenantID, uuid)
}

// ReadDesiredByID returns the current desired config by internal device id (nil if none).
func (s *Store) ReadDesiredByID(ctx context.Context, deviceID int64) *DeviceConfig {
	return s.readConfig(ctx, `device_config_desired`, deviceID)
}

// ReadReportedByID returns the device-reported applied config by internal id (nil if none).
func (s *Store) ReadReportedByID(ctx context.Context, deviceID int64) *DeviceConfig {
	return s.readConfig(ctx, `device_config_reported`, deviceID)
}

// --- temporary high-frequency tracking ---

// StartTrackMode records/extends a tracking session. prev_loc is set only on first
// start (kept on re-start so the original interval is preserved for revert).
func (s *Store) StartTrackMode(ctx context.Context, deviceID int64, prevLoc *int, revertAt time.Time) error {
	const q = `INSERT INTO track_mode (device_id, prev_loc, revert_at) VALUES ($1,$2,$3)
		ON CONFLICT (device_id) DO UPDATE SET revert_at = EXCLUDED.revert_at`
	_, err := s.Pool.Exec(ctx, q, deviceID, prevLoc, revertAt)
	return err
}

// TrackModeOf returns the session's prev_loc and revert time (revertAt nil = none).
func (s *Store) TrackModeOf(ctx context.Context, deviceID int64) (prevLoc *int, revertAt *time.Time, err error) {
	err = s.Pool.QueryRow(ctx, `SELECT prev_loc, revert_at FROM track_mode WHERE device_id=$1`, deviceID).Scan(&prevLoc, &revertAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	return prevLoc, revertAt, err
}

// ClearTrackMode ends a tracking session.
func (s *Store) ClearTrackMode(ctx context.Context, deviceID int64) error {
	_, err := s.Pool.Exec(ctx, `DELETE FROM track_mode WHERE device_id=$1`, deviceID)
	return err
}

// ExpiredTrack is a tracking session past its revert time.
type ExpiredTrack struct {
	DeviceID int64
	SN       string
	PrevLoc  *int
}

// ExpiredTrackModes returns sessions whose revert time has passed.
func (s *Store) ExpiredTrackModes(ctx context.Context) ([]ExpiredTrack, error) {
	const q = `SELECT t.device_id, d.sn, t.prev_loc
		FROM track_mode t JOIN devices d ON d.id = t.device_id
		WHERE t.revert_at <= now()`
	rows, err := s.Pool.Query(ctx, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExpiredTrack
	for rows.Next() {
		var e ExpiredTrack
		if err := rows.Scan(&e.DeviceID, &e.SN, &e.PrevLoc); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
