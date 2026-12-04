// Package sim publishes synthetic device traffic for demos (mode=sim).
package sim

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"math/rand"
	"time"

	"github.com/ml307c/locsrv/internal/broker"
	"github.com/ml307c/locsrv/internal/config"
	"github.com/ml307c/locsrv/internal/store"
)

// Run provisions a demo tenant + devices (if absent) and animates them on the map.
func Run(ctx context.Context, cfg *config.Config, st *store.Store, log *slog.Logger, count int, interval time.Duration) error {
	tenantID, err := ensureDemoTenant(ctx, st)
	if err != nil {
		return err
	}
	sns, err := ensureDemoDevices(ctx, st, tenantID, count)
	if err != nil {
		return err
	}

	cli, err := broker.Connect(cfg, broker.ClientID("locsrv-sim-"))
	if err != nil {
		return err
	}
	defer cli.Disconnect(250)

	// Per-device walking state, spread around central Beijing.
	type st2 struct{ lat, lon, cog float64 }
	state := make([]st2, len(sns))
	rng := rand.New(rand.NewSource(1)) //nolint:gosec // deterministic demo data, not security-sensitive
	for i := range sns {
		state[i] = st2{lat: 39.90 + rng.Float64()*0.05, lon: 116.39 + rng.Float64()*0.05}
		cli.Publish(broker.Topic(cfg.TopicBase, sns[i], "status"), 1, true, []byte(`{"online":true}`))
	}
	log.Info("sim running", "devices", len(sns), "interval", interval)

	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-t.C:
			for i, sn := range sns {
				s := &state[i]
				s.cog += (rng.Float64() - 0.5) * 40
				spd := 5 + rng.Float64()*30
				rad := s.cog * 3.14159 / 180
				step := spd / 3600.0 / 111.0 * (interval.Seconds())
				s.lat += step * math.Cos(rad)
				s.lon += step * math.Sin(rad)
				payload := fmt.Sprintf(
					`{"ts":%d,"fix":"3d","lat":%.6f,"lon":%.6f,"alt":50.0,"spd":%.1f,"cog":%.1f,"sat":12,"hdop":0.8,"ag":true}`,
					time.Now().Unix(), s.lat, s.lon, spd, mod360(s.cog))
				cli.Publish(broker.Topic(cfg.TopicBase, sn, "location"), 1, false, []byte(payload))
			}
		}
	}
}

func ensureDemoTenant(ctx context.Context, st *store.Store) (int64, error) {
	var id int64
	err := st.Pool.QueryRow(ctx, `SELECT id FROM tenants WHERE name='Demo'`).Scan(&id)
	if err == nil {
		return id, nil
	}
	t, err := st.CreateTenant(ctx, "Demo", "standard", 0, 0)
	if err != nil {
		return 0, err
	}
	return t.ID, nil
}

func ensureDemoDevices(ctx context.Context, st *store.Store, tenantID int64, count int) ([]string, error) {
	if count <= 0 {
		count = 5
	}
	sns := make([]string, 0, count)
	for i := 1; i <= count; i++ {
		sn := fmt.Sprintf("SIM-%04d", i)
		if _, err := st.DeviceBySN(ctx, sn); err != nil {
			name := fmt.Sprintf("Demo Tracker %d", i)
			if _, err := st.CreateDevice(ctx, tenantID, nil, sn, name, "", "asset"); err != nil {
				return nil, err
			}
		}
		sns = append(sns, sn)
	}
	return sns, nil
}

func mod360(x float64) float64 {
	for x < 0 {
		x += 360
	}
	for x >= 360 {
		x -= 360
	}
	return x
}
