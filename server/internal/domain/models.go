// Package domain holds shared data types used across the API, store and services.
package domain

import (
	"encoding/json"
	"time"
)

// ConfigPush is one config-push attempt and whether the device confirmed it.
type ConfigPush struct {
	ID          int64           `json:"id"`
	TS          int64           `json:"ts"`
	Payload     json.RawMessage `json:"payload"`
	Status      string          `json:"status"` // pending | confirmed
	PushedAt    time.Time       `json:"pushed_at"`
	ConfirmedAt *time.Time      `json:"confirmed_at,omitempty"`
}

// Command is one downlink action command and its ack state.
type Command struct {
	ID         int64           `json:"id"`
	Cmd        string          `json:"cmd"`
	Status     string          `json:"status"` // sent | acked | failed
	SentAt     time.Time       `json:"sent_at"`
	AckedAt    *time.Time      `json:"acked_at,omitempty"`
	AckPayload json.RawMessage `json:"ack_payload,omitempty"`
}

// Role constants. superadmin is platform-wide (tenant_id NULL); the rest are tenant-scoped.
const (
	RoleSuperadmin = "superadmin"
	RoleAdmin      = "admin"
	RoleOperator   = "operator"
	RoleViewer     = "viewer"
)

// Tenant is an isolation boundary owning devices and users.
type Tenant struct {
	ID          int64     `json:"-"`
	UUID        string    `json:"id"`
	Name        string    `json:"name"`
	Status      string    `json:"status"`
	Plan        string    `json:"plan"`
	MaxDevices  int       `json:"max_devices"` // 0 = unlimited
	MaxUsers    int       `json:"max_users"`   // 0 = unlimited
	DeviceCount int       `json:"device_count"`
	UserCount   int       `json:"user_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// User is an operator/admin account.
type User struct {
	ID         int64     `json:"-"`
	UUID       string    `json:"id"`
	TenantID   *int64    `json:"-"`
	TenantUUID *string   `json:"tenant_id,omitempty"`
	Email      string    `json:"email"`
	Name       string    `json:"name"`
	Role       string    `json:"role"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
}

// Device is a tracker registered to a tenant.
type Device struct {
	ID          int64      `json:"-"`
	UUID        string     `json:"id"`
	TenantUUID  string     `json:"tenant_id"`
	GroupUUID   *string    `json:"group_id,omitempty"`
	GroupName   *string    `json:"group_name,omitempty"`
	SN          string     `json:"sn"`
	IMEI        string     `json:"imei,omitempty"`
	ICCID       string     `json:"iccid,omitempty"` // SIM card id, auto-captured from telemetry
	Name        string     `json:"name"`
	Scenario    string     `json:"scenario,omitempty"`
	Model       string     `json:"model,omitempty"`      // device variant, e.g. ML307A-GSLN (gates OTA)
	TopicBase   string     `json:"topic_base,omitempty"` // MQTT cluster it currently publishes under
	SeedEnabled bool       `json:"seed_enabled"`         // server-side AGNSS seed (refloc) injection on/off
	Owner       *string    `json:"owner,omitempty"`
	Contact     *string    `json:"contact,omitempty"`
	Plate       *string    `json:"plate,omitempty"`
	Driver      *string    `json:"driver,omitempty"`
	Icon        *string    `json:"icon,omitempty"`
	Note        *string    `json:"note,omitempty"`
	SimExpiry   *string    `json:"sim_expiry,omitempty"` // YYYY-MM-DD
	Status      string     `json:"status"`
	Online      bool       `json:"online"`
	Armed       bool       `json:"armed"`
	LastSeenAt  *time.Time `json:"last_seen_at,omitempty"`
	LastFixTS   *time.Time `json:"last_fix_ts,omitempty"`
	LastLat     *float64   `json:"lat,omitempty"`
	LastLon     *float64   `json:"lon,omitempty"`
	LastFixType *string    `json:"last_fix_type,omitempty"`
	LastBattery *int       `json:"last_battery,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

// Group is a device grouping within a tenant.
type Group struct {
	ID          int64     `json:"-"`
	UUID        string    `json:"id"`
	Name        string    `json:"name"`
	ParentID    *string   `json:"parent_id,omitempty"` // parent group uuid (nesting)
	DeviceCount int       `json:"device_count"`
	CreatedAt   time.Time `json:"created_at"`
}

// Geofence is a circular or polygonal zone bound to a device, a group, or the
// whole tenant. Geometry is stored/returned in WGS-84.
type Geofence struct {
	ID         int64           `json:"-"`
	UUID       string          `json:"id"`
	Name       string          `json:"name"`
	Kind       string          `json:"kind"`    // circle | polygon
	Trigger    string          `json:"trigger"` // enter | exit | both
	Enabled    bool            `json:"enabled"`
	Scope      string          `json:"scope"` // device | group | tenant
	DeviceUUID *string         `json:"device_id,omitempty"`
	GroupUUID  *string         `json:"group_id,omitempty"`
	Center     *[2]float64     `json:"center,omitempty"` // [lon,lat]
	RadiusM    *float64        `json:"radius_m,omitempty"`
	Polygon    [][2]float64    `json:"polygon,omitempty"` // [[lon,lat],...]
	DwellS     *int            `json:"dwell_s,omitempty"` // require inside this long before enter alert
	Schedule   json.RawMessage `json:"schedule,omitempty"`
	CreatedAt  time.Time       `json:"created_at"`
}

// Discovered is an unregistered SN seen on the broker, awaiting confirmation.
type Discovered struct {
	SN        string    `json:"sn"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	MsgCount  int64     `json:"msg_count"`
	LastTopic string    `json:"last_topic,omitempty"`
	Lat       *float64  `json:"lat,omitempty"`
	Lon       *float64  `json:"lon,omitempty"`
}

// Locinfo is the latest auxiliary-positioning detail (cell or wifi) for a device.
type Locinfo struct {
	Src        string          `json:"src"`
	TS         int64           `json:"ts"`
	Payload    json.RawMessage `json:"payload"`
	ReceivedAt time.Time       `json:"received_at"`
}

// LbsLookup is one recorded 基站/WiFi positioning operation (success or failure).
type LbsLookup struct {
	ID        int64      `json:"id"`
	Src       string     `json:"src"`
	OK        bool       `json:"ok"`
	Lat       *float64   `json:"lat,omitempty"`
	Lon       *float64   `json:"lon,omitempty"`
	Radius    *int       `json:"radius,omitempty"`
	ScanAt    *time.Time `json:"scan_at,omitempty"`
	Err       string     `json:"err,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
}

// Alert is a generated event (geofence enter/exit, offline, etc.).
type Alert struct {
	ID          int64      `json:"id"`
	Type        string     `json:"type"`
	Severity    string     `json:"severity"`
	DeviceUUID  string     `json:"device_id"`
	DeviceName  string     `json:"device_name"`
	Geofence    *string    `json:"geofence,omitempty"`
	Lat         *float64   `json:"lat,omitempty"`
	Lon         *float64   `json:"lon,omitempty"`
	TS          time.Time  `json:"ts"`
	State       string     `json:"state"`
	Assignee    *string    `json:"assignee,omitempty"` // assigned user's name/email
	Note        *string    `json:"note,omitempty"`
	SnoozeUntil *time.Time `json:"snooze_until,omitempty"`
}

// FirmwareVersion is a reported firmware version and how many devices run it.
type FirmwareVersion struct {
	Version string `json:"version"`
	Count   int    `json:"count"`
}

// FirmwareRelease is a registered, uploadable firmware package, scoped to one
// device model (variant-level, e.g. ML307A-GSLN). OTA only targets matching models.
type FirmwareRelease struct {
	ID        int64     `json:"-"`
	UUID      string    `json:"id"`
	Version   string    `json:"version"`
	Model     string    `json:"model,omitempty"` // target device model; empty = legacy/untagged
	URL       string    `json:"url"`
	MD5       string    `json:"md5,omitempty"`
	Note      string    `json:"note,omitempty"`
	CreatedBy string    `json:"created_by,omitempty"` // uploader display name/email
	CreatedAt time.Time `json:"created_at"`
}

// DeviceUpgrade is a device's OTA-relevant state for the system-upgrade console.
type DeviceUpgrade struct {
	ID             string     `json:"id"` // device uuid
	Name           string     `json:"name"`
	SN             string     `json:"sn"`
	Model          string     `json:"model,omitempty"` // device model; only same-model releases are offered
	Online         bool       `json:"online"`
	LastSeenAt     *time.Time `json:"last_seen_at,omitempty"`
	CurrentVersion string     `json:"current_version,omitempty"` // latest reported fw ("" if never reported)
	OTATarget      string     `json:"ota_target,omitempty"`      // version of the most recent ota command
	OTAStatus      string     `json:"ota_status,omitempty"`      // sent | acked | failed | timeout
	OTASentAt      *time.Time `json:"ota_sent_at,omitempty"`
	OTAProgress    string     `json:"ota_progress,omitempty"` // latest ota ack payload JSON (stage/pct) for live progress
}

// ShareLink is a time-limited read-only device-location share.
type ShareLink struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

// AuditLog is one recorded mutating operation, with the acting user resolved.
type AuditLog struct {
	ID     int64     `json:"id"`
	Actor  string    `json:"actor"` // name/email of the acting user ("" if deleted)
	Method string    `json:"method"`
	Path   string    `json:"path"`
	Status int       `json:"status"`
	IP     string    `json:"ip,omitempty"`
	TS     time.Time `json:"ts"`
}

// NotifyChannel is an outbound alert delivery target (Feishu bot / generic webhook).
// The secret is never serialised back to clients; HasSecret indicates one is set.
type NotifyChannel struct {
	ID          int64           `json:"-"`
	UUID        string          `json:"id"`
	Name        string          `json:"name"`
	Type        string          `json:"type"` // feishu | webhook | sms | email | webpush
	URL         string          `json:"url"`
	MinSeverity string          `json:"min_severity"` // info | warning | critical
	EventTypes  []string        `json:"event_types,omitempty"`
	Enabled     bool            `json:"enabled"`
	HasSecret   bool            `json:"has_secret"`
	Config      json.RawMessage `json:"config,omitempty"`      // type-specific settings (sensitive keys blanked on read)
	QuietStart  string          `json:"quiet_start,omitempty"` // "HH:MM" DND window start
	QuietEnd    string          `json:"quiet_end,omitempty"`   // "HH:MM" DND window end
	QuietTz     string          `json:"quiet_tz,omitempty"`    // IANA tz for the window
	CreatedAt   time.Time       `json:"created_at"`
}

// Position is a single live/last point for the map.
type Position struct {
	DeviceUUID string    `json:"device_id"`
	SN         string    `json:"sn"`
	Name       string    `json:"name"`
	Lat        float64   `json:"lat"`
	Lon        float64   `json:"lon"`
	TS         time.Time `json:"ts"`
	Online     bool      `json:"online"`
	FixType    string    `json:"fix,omitempty"`
	Battery    *int      `json:"battery,omitempty"`
}

// TrackPoint is one point of a historical trajectory. Alt/Sat/Hdop/Fix are only
// populated for raw points (the 1m aggregate keeps just position/speed/heading).
type TrackPoint struct {
	TS   int64   `json:"ts"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Spd  float64 `json:"spd,omitempty"`
	Cog  float64 `json:"cog,omitempty"`
	Alt  float64 `json:"alt,omitempty"`  // metres
	Sat  int     `json:"sat,omitempty"`  // satellites used in the fix
	Hdop float64 `json:"hdop,omitempty"` // horizontal dilution of precision
	Fix  string  `json:"fix,omitempty"`  // 2d|3d|lbs
}

// NearbyDevice is a device returned by the KNN "find nearest" query.
type NearbyDevice struct {
	DeviceUUID string  `json:"device_id"`
	SN         string  `json:"sn"`
	Name       string  `json:"name"`
	DistanceM  float64 `json:"distance_m"`
	Lat        float64 `json:"lat"`
	Lon        float64 `json:"lon"`
	Online     bool    `json:"online"`
}
