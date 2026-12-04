package api

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ml307c/locsrv/internal/store"
)

func nowUnix() int64 { return time.Now().Unix() }

// deviceSleeping reports whether the device's last telemetry shows it in a power-save
// sleep mode (P1/P2). Used to reject non-wake commands so routine downlinks don't keep
// waking a sleeping device. Fail-open (returns false) if state is unknown.
func deviceSleeping(ctx context.Context, st *store.Store, deviceID int64) bool {
	ti, ok, err := st.LatestTelemetry(ctx, deviceID)
	if err != nil || !ok || ti.PM == nil {
		return false
	}
	if *ti.PM != 1 && *ti.PM != 2 {
		return false
	}
	// pm says sleeping, but telemetry lags a full report cycle. If a `wake` command was
	// acked more recently than this telemetry, the device has since woken → treat as awake
	// so locate/commands aren't wrongly rejected right after a confirmed manual wake.
	if woke, werr := st.WokeAfterLastTelemetry(ctx, deviceID); werr == nil && woke {
		return false
	}
	return true
}

// nextWakeEpoch estimates when a sleeping device will next wake (unix sec), or 0 if
// not applicable. profile: 1=duty-cycle (lastSeen + wake period), 2=window (device sleeps
// during [w0,w1) UTC minutes → next wake is the next w1 boundary). Used to render a
// "距下次唤醒" countdown on the dashboard.
func nextWakeEpoch(profile, wake, w0, w1 *int, lastSeenUnix int64) int64 {
	if profile == nil {
		return 0
	}
	switch *profile {
	case 1: // duty-cycle: woke last at ~lastSeen, sleeps `wake` seconds between reports
		if wake == nil || *wake <= 0 || lastSeenUnix <= 0 {
			return 0
		}
		return lastSeenUnix + int64(*wake)
	case 2: // window: wakes at the w1 boundary (minute-of-day, UTC)
		if w0 == nil || w1 == nil || *w0 == *w1 {
			return 0
		}
		return nextMinuteOfDayUTC(*w1)
	}
	return 0
}

// nextMinuteOfDayUTC returns the next unix time at the given minute-of-day in UTC.
func nextMinuteOfDayUTC(minute int) int64 {
	now := time.Now().UTC()
	t := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).Add(time.Duration(minute) * time.Minute)
	if !t.After(now) {
		t = t.Add(24 * time.Hour)
	}
	return t.Unix()
}

// buildConfigPayload renders the device-facing config JSON (ts + set fields only).
func buildConfigPayload(c store.DeviceConfig) []byte {
	m := map[string]any{"ts": c.TS}
	if c.Loc != nil {
		m["loc"] = *c.Loc
	}
	if c.Status != nil {
		m["status"] = *c.Status
	}
	if c.Move != nil {
		m["move"] = *c.Move
	}
	if c.Agnss != nil {
		m["agnss"] = *c.Agnss
	}
	if c.PM != nil {
		m["pm"] = *c.PM
	}
	if c.Wake != nil {
		m["wake"] = *c.Wake
	}
	if c.W0 != nil {
		m["w0"] = *c.W0
	}
	if c.W1 != nil {
		m["w1"] = *c.W1
	}
	if c.Log != nil {
		m["log"] = *c.Log
	}
	b, _ := json.Marshal(m)
	return b
}
