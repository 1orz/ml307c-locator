package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/ml307c/locsrv/internal/domain"
)

// sensitiveConfigKeys are blanked before a channel's config is returned to clients,
// so secrets (e.g. an Aliyun access-key secret) never leave the server on read.
var sensitiveConfigKeys = []string{"access_key_secret", "secret", "password", "token"}

// redactConfig blanks known-sensitive keys in a channel config JSON object.
func redactConfig(raw []byte) json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	for _, k := range sensitiveConfigKeys {
		if _, ok := m[k]; ok {
			m[k] = ""
		}
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil
	}
	return out
}

// ListNotifyChannels returns a tenant's notification channels (secret + sensitive
// config fields withheld).
func (s *Store) ListNotifyChannels(ctx context.Context, tenantID *int64) ([]domain.NotifyChannel, error) {
	const q = `SELECT uuid::text, name, type, COALESCE(url,''), min_severity, event_types, enabled,
		(secret IS NOT NULL AND secret <> ''), config,
		COALESCE(quiet_start,''), COALESCE(quiet_end,''), COALESCE(quiet_tz,''), created_at
		FROM notify_channels
		WHERE ($1::bigint IS NULL OR tenant_id = $1)
		ORDER BY created_at DESC`
	rows, err := s.Pool.Query(ctx, q, tenantID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.NotifyChannel
	for rows.Next() {
		var c domain.NotifyChannel
		var cfg []byte
		if err := rows.Scan(&c.UUID, &c.Name, &c.Type, &c.URL, &c.MinSeverity,
			&c.EventTypes, &c.Enabled, &c.HasSecret, &cfg,
			&c.QuietStart, &c.QuietEnd, &c.QuietTz, &c.CreatedAt); err != nil {
			return nil, err
		}
		c.Config = redactConfig(cfg)
		out = append(out, c)
	}
	return out, rows.Err()
}

// NotifyChannelInput carries the mutable fields for create/update.
type NotifyChannelInput struct {
	Name        string
	Type        string
	URL         string
	Secret      *string // nil = keep (update) / clear-or-set otherwise
	MinSeverity string
	EventTypes  []string
	Enabled     bool
	Config      json.RawMessage // nil = keep (update)
	QuietStart  string
	QuietEnd    string
	QuietTz     string
}

// CreateNotifyChannel inserts a channel and returns its uuid.
func (s *Store) CreateNotifyChannel(ctx context.Context, tenantID int64, in NotifyChannelInput) (string, error) {
	const q = `INSERT INTO notify_channels
		(tenant_id, name, type, url, secret, min_severity, event_types, enabled, config, quiet_start, quiet_end, quiet_tz)
		VALUES ($1,$2,$3,NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,NULLIF($10,''),NULLIF($11,''),NULLIF($12,''))
		RETURNING uuid::text`
	secret := ""
	if in.Secret != nil {
		secret = *in.Secret
	}
	var cfg any
	if len(in.Config) > 0 {
		cfg = []byte(in.Config)
	}
	var uuid string
	err := s.Pool.QueryRow(ctx, q, tenantID, in.Name, in.Type, in.URL, secret, in.MinSeverity,
		in.EventTypes, in.Enabled, cfg, in.QuietStart, in.QuietEnd, in.QuietTz).Scan(&uuid)
	return uuid, err
}

// UpdateNotifyChannel replaces mutable fields. secret nil = keep; config nil = keep.
func (s *Store) UpdateNotifyChannel(ctx context.Context, tenantID *int64, uuid string, in NotifyChannelInput) error {
	const q = `UPDATE notify_channels SET
		name = COALESCE(NULLIF($3,''), name),
		url = CASE WHEN $4::text IS NULL THEN url ELSE NULLIF($4,'') END,
		min_severity = COALESCE(NULLIF($5,''), min_severity),
		secret = CASE WHEN $6::text IS NULL THEN secret ELSE NULLIF($6,'') END,
		event_types = $7,
		enabled = $8,
		-- When a new config is supplied but carries no non-empty access_key_secret (the SMS
		-- edit case: the secret field is left blank to keep the stored one), preserve the
		-- previously-stored secret by merging it back in — otherwise a plain replace would
		-- wipe the AccessKey Secret on every edit that didn't retype it.
		config = CASE
			WHEN $9::jsonb IS NULL THEN config
			WHEN COALESCE($9::jsonb->>'access_key_secret','') <> '' THEN $9
			ELSE $9::jsonb || (CASE WHEN COALESCE(config->>'access_key_secret','') <> ''
				THEN jsonb_build_object('access_key_secret', config->>'access_key_secret')
				ELSE '{}'::jsonb END)
		END,
		quiet_start = NULLIF($10,''),
		quiet_end = NULLIF($11,''),
		quiet_tz = NULLIF($12,'')
		WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	var urlArg *string
	if in.URL != "" {
		urlArg = &in.URL
	}
	var cfg any
	if len(in.Config) > 0 {
		cfg = []byte(in.Config)
	}
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID, in.Name, urlArg, in.MinSeverity,
		in.Secret, in.EventTypes, in.Enabled, cfg, in.QuietStart, in.QuietEnd, in.QuietTz)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DeleteNotifyChannel removes a channel within tenant scope.
func (s *Store) DeleteNotifyChannel(ctx context.Context, tenantID *int64, uuid string) error {
	const q = `DELETE FROM notify_channels WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	ct, err := s.Pool.Exec(ctx, q, uuid, tenantID)
	if err != nil {
		return err
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// NotifyChannelTarget carries the raw send fields (incl. secret + config) for a test send.
type NotifyChannelTarget struct {
	ID       int64
	TenantID int64
	Type     string
	URL      string
	Secret   string
	Config   []byte
}

// NotifyChannelForSend loads a channel's send fields (secret + config included) within scope.
func (s *Store) NotifyChannelForSend(ctx context.Context, tenantID *int64, uuid string) (NotifyChannelTarget, error) {
	var t NotifyChannelTarget
	const q = `SELECT id, tenant_id, type, COALESCE(url,''), COALESCE(secret,''), config FROM notify_channels
		WHERE uuid = $1::uuid AND ($2::bigint IS NULL OR tenant_id = $2)`
	err := s.Pool.QueryRow(ctx, q, uuid, tenantID).Scan(&t.ID, &t.TenantID, &t.Type, &t.URL, &t.Secret, &t.Config)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// DeliveryJob is one (alert, channel) pair awaiting delivery, with everything the
// dispatcher needs to render and send.
type DeliveryJob struct {
	AlertID     int64
	ChannelID   int64
	TenantID    int64
	ChannelType string
	URL         string
	Secret      string
	Config      []byte
	QuietStart  string
	QuietEnd    string
	QuietTz     string
	AlertType   string
	Severity    string
	DeviceName  string
	Geofence    *string
	Context     []byte
	TS          time.Time
	Attempts    int
}

// PendingDeliveries returns (alert, channel) pairs that still need delivery: recent
// alerts matched to enabled channels by severity + event-type filters, minus those
// already sent, with a short backoff before retrying failures.
func (s *Store) PendingDeliveries(ctx context.Context, limit int) ([]DeliveryJob, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	const q = `
		SELECT a.id, c.id, a.tenant_id, c.type, COALESCE(c.url,''), COALESCE(c.secret,''),
		       c.config, COALESCE(c.quiet_start,''), COALESCE(c.quiet_end,''), COALESCE(c.quiet_tz,''),
		       a.type, a.severity, COALESCE(d.name, d.sn), f.name, a.context, a.ts,
		       COALESCE(dl.attempts, 0)
		FROM alerts a
		JOIN notify_channels c ON c.tenant_id = a.tenant_id AND c.enabled
		JOIN devices d ON d.id = a.device_id
		LEFT JOIN geofences f ON f.id = a.geofence_id
		LEFT JOIN alert_deliveries dl ON dl.alert_id = a.id AND dl.channel_id = c.id
		WHERE a.ts > now() - interval '30 minutes'
		  AND (a.snooze_until IS NULL OR a.snooze_until < now())
		  AND (c.event_types IS NULL OR a.type = ANY(c.event_types))
		  AND (CASE a.severity WHEN 'critical' THEN 3 WHEN 'warning' THEN 2 ELSE 1 END)
		    >= (CASE c.min_severity WHEN 'critical' THEN 3 WHEN 'warning' THEN 2 ELSE 1 END)
		  AND (dl.alert_id IS NULL
		       OR (dl.status = 'failed' AND dl.attempts < 5 AND dl.updated_at < now() - interval '60 seconds'))
		ORDER BY a.ts
		LIMIT $1`
	rows, err := s.Pool.Query(ctx, q, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DeliveryJob
	for rows.Next() {
		var j DeliveryJob
		if err := rows.Scan(&j.AlertID, &j.ChannelID, &j.TenantID, &j.ChannelType, &j.URL, &j.Secret,
			&j.Config, &j.QuietStart, &j.QuietEnd, &j.QuietTz,
			&j.AlertType, &j.Severity, &j.DeviceName, &j.Geofence, &j.Context, &j.TS, &j.Attempts); err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, rows.Err()
}

// MarkDelivery upserts a delivery result, incrementing the attempt counter.
func (s *Store) MarkDelivery(ctx context.Context, alertID, channelID int64, ok bool, errMsg string) error {
	status := "sent"
	if !ok {
		status = "failed"
	}
	const q = `INSERT INTO alert_deliveries (alert_id, channel_id, status, attempts, last_error, updated_at)
		VALUES ($1,$2,$3,1,NULLIF($4,''), now())
		ON CONFLICT (alert_id, channel_id) DO UPDATE SET
		  status = $3, attempts = alert_deliveries.attempts + 1,
		  last_error = NULLIF($4,''), updated_at = now()`
	_, err := s.Pool.Exec(ctx, q, alertID, channelID, status, errMsg)
	return err
}
