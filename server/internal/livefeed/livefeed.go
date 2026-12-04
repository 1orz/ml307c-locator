// Package livefeed defines the real-time event published by ingest and consumed
// by the realtime hub via Redis pub/sub.
package livefeed

import (
	"context"
	"encoding/json"

	"github.com/redis/go-redis/v9"
)

// Channel is the single Redis pub/sub channel carrying all live events.
const Channel = "live"

// Event is one real-time update broadcast to subscribed browsers.
type Event struct {
	Ev      string  `json:"ev"`               // "fix" | "status" | "alert"
	Tenant  int64   `json:"-"`                // routing only, not sent to client
	Device  string  `json:"dev"`              // device uuid
	SN      string  `json:"sn"`               // device serial
	Lat     float64 `json:"lat,omitempty"`    // WGS-84
	Lon     float64 `json:"lon,omitempty"`    // WGS-84
	TS      int64   `json:"ts,omitempty"`     // unix seconds
	Cog     float64 `json:"cog,omitempty"`    // heading deg
	Spd     float64 `json:"spd,omitempty"`    // km/h
	Alt     float64 `json:"alt,omitempty"`    // metres
	Online  bool    `json:"online"`           // online flag (status events)
	FixType string  `json:"fix,omitempty"`    // 2d|3d|lbs
	Req     string  `json:"req,omitempty"`    // locate correlation id (lbs fix answering a manual request)
	Radius  float64 `json:"radius,omitempty"` // accuracy radius in metres for lbs fixes
	// alert events
	AlertID   int64  `json:"alert_id,omitempty"`
	AlertType string `json:"alert_type,omitempty"`
	Severity  string `json:"severity,omitempty"`
	Message   string `json:"msg,omitempty"`
}

// envelope wraps an event with the tenant id for cross-instance routing.
type envelope struct {
	Tenant int64           `json:"t"`
	Data   json.RawMessage `json:"d"`
}

// Publish sends an event to the Redis live channel.
func Publish(ctx context.Context, rdb *redis.Client, e Event) error {
	data, err := json.Marshal(e)
	if err != nil {
		return err
	}
	env, err := json.Marshal(envelope{Tenant: e.Tenant, Data: data})
	if err != nil {
		return err
	}
	return rdb.Publish(ctx, Channel, env).Err()
}

// Decode parses a raw pub/sub payload back into tenant id and event JSON.
func Decode(payload string) (tenant int64, data []byte, err error) {
	var env envelope
	if err = json.Unmarshal([]byte(payload), &env); err != nil {
		return 0, nil, err
	}
	return env.Tenant, env.Data, nil
}
