// Package ingest consumes device MQTT traffic and persists it.
package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/ml307c/locsrv/internal/amap"
	"github.com/ml307c/locsrv/internal/broker"
	"github.com/ml307c/locsrv/internal/cache"
	"github.com/ml307c/locsrv/internal/config"
	"github.com/ml307c/locsrv/internal/lbs"
	"github.com/ml307c/locsrv/internal/livefeed"
	"github.com/ml307c/locsrv/internal/notify"
	"github.com/ml307c/locsrv/internal/store"
	"github.com/redis/go-redis/v9"
)

// lbsMinInterval throttles automatic LBS lookups per device to bound AMap quota.
const lbsMinInterval = 30 * time.Second

type locationPayload struct {
	TS   int64   `json:"ts"`
	Fix  string  `json:"fix"`
	Lat  float64 `json:"lat"`
	Lon  float64 `json:"lon"`
	Alt  float64 `json:"alt"`
	Spd  float64 `json:"spd"`
	Cog  float64 `json:"cog"`
	Sat  int     `json:"sat"`
	Hdop float64 `json:"hdop"`
	Ag   bool    `json:"ag"`
}

type statusPayload struct {
	Online bool   `json:"online"`
	Gfix   string `json:"gfix"` // current GNSS fix: none|2d|3d (reported every status cycle)
}

type reportedPayload struct {
	TS     int64 `json:"ts"`
	Loc    *int  `json:"loc"`
	Status *int  `json:"status"`
	Move   *bool `json:"move"`
	Agnss  *int  `json:"agnss"`
	PM     *int  `json:"pm"`
	Wake   *int  `json:"wake"`
	W0     *int  `json:"w0"`
	W1     *int  `json:"w1"`
	Log    *int  `json:"log"`
}

type consumer struct {
	cfg   *config.Config
	st    *store.Store
	rdb   *redis.Client
	log   *slog.Logger
	mu    sync.RWMutex
	cache map[string]store.DeviceRef // sn -> ref

	amap    *amap.Client // nil when LBS positioning is not configured
	lbsMu   sync.Mutex
	lastLBS map[int64]time.Time // device id -> last automatic LBS lookup

	pub mqtt.Client // downlink publisher (reuses the ingest connection) for AGNSS seed pushes
}

// Run starts the ingest consumer until ctx is cancelled.
func Run(ctx context.Context, cfg *config.Config, st *store.Store, log *slog.Logger) error {
	rdb, err := cache.New(ctx, cfg.RedisURL)
	if err != nil {
		return err
	}
	defer rdb.Close()

	c := &consumer{
		cfg: cfg, st: st, rdb: rdb, log: log,
		cache:   map[string]store.DeviceRef{},
		amap:    amap.New(cfg.AmapWSKey, cfg.AmapWSPrivate),
		lastLBS: map[int64]time.Time{},
	}
	if c.amap != nil {
		log.Info("LBS positioning enabled (AMap IoT)")
	}

	cli, err := broker.Connect(cfg, broker.ClientID("locsrv-ingest-"))
	if err != nil {
		return err
	}
	defer cli.Disconnect(250)
	// Reuse the ingest connection to push AGNSS seed commands downlink. The server
	// MQTT account is ACL-unrestricted, so it may publish to any device's cmd topic.
	c.pub = cli

	// Single ingest: subscribe directly (a $share group + CleanSession=false leaks
	// orphaned persistent sessions that black-hole messages). Re-introduce $share
	// only when running multiple ingest replicas.
	// Subscribe to the whole root cluster (e.g. dev/#) so devices on any model-specific
	// sub-cluster (dev/ml307c_gc, dev/ml307a_gsln, ...) are all received; SN and model
	// are derived per message. This makes ingest topic-prefix agnostic across models.
	root := cfg.TopicBase
	if i := strings.IndexByte(root, '/'); i > 0 {
		root = root[:i]
	}
	topic := root + "/#"
	tok := cli.Subscribe(topic, 1, func(_ mqtt.Client, m mqtt.Message) {
		c.handle(ctx, m.Topic(), m.Payload(), m.Retained())
	})
	if !tok.WaitTimeout(10*time.Second) || tok.Error() != nil {
		return errors.New("ingest subscribe failed")
	}
	log.Info("ingest subscribed", "topic", topic)

	// Device-health maintenance runs in-process here (no separate worker is deployed):
	// offline detection + stale-command expiry.
	go c.runOfflineSweeper(ctx)
	go c.runCommandExpirer(ctx)
	go c.runNotifyDispatcher(ctx)

	<-ctx.Done()
	return nil
}

// runNotifyDispatcher pushes generated alerts to configured outbound channels
// (Feishu / webhook), recording each delivery for retry. Alerts thus reach users
// who aren't currently watching the web app — the whole point of the alert.
func (c *consumer) runNotifyDispatcher(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			jobs, err := c.st.PendingDeliveries(ctx, 200)
			if err != nil {
				c.log.Error("notify pending", "err", err)
				continue
			}
			for _, j := range jobs {
				// Respect the channel's Do-Not-Disturb window: leave the job pending so
				// it delivers once the window ends (or ages out of the 30-min horizon).
				if notify.InQuietHours(j.QuietStart, j.QuietEnd, j.QuietTz) {
					continue
				}
				msg := composeAlertMessage(j)
				var sendErr error
				if j.ChannelType == "webpush" {
					sendErr = c.deliverWebPush(ctx, j, msg)
				} else {
					sendErr = notify.Send(ctx, notify.Channel{
						Type: j.ChannelType, URL: j.URL, Secret: j.Secret, Config: j.Config,
					}, msg)
				}
				errMsg := ""
				if sendErr != nil {
					errMsg = sendErr.Error()
					c.log.Warn("notify send failed", "channel", j.ChannelID, "alert", j.AlertID, "err", sendErr)
				}
				if e := c.st.MarkDelivery(ctx, j.AlertID, j.ChannelID, sendErr == nil, errMsg); e != nil {
					c.log.Error("notify mark delivery", "err", e)
				}
			}
		}
	}
}

var alertTypeLabels = map[string]string{
	"geofence_enter": "进入围栏",
	"geofence_exit":  "离开围栏",
	"movement":       "移动报警（防盗）",
	"low_battery":    "低电量",
	"offline":        "设备离线",
}

// composeAlertMessage renders a DeliveryJob into a human-readable notification.
func composeAlertMessage(j store.DeliveryJob) notify.Message {
	label := alertTypeLabels[j.AlertType]
	if label == "" {
		label = j.AlertType
	}
	var extra string
	if len(j.Context) > 0 {
		var m map[string]any
		if json.Unmarshal(j.Context, &m) == nil {
			if v, ok := m["spd"].(float64); ok {
				extra += fmt.Sprintf("\n**速度**：%.0f km/h", v)
			}
			if v, ok := m["battery"].(float64); ok {
				extra += fmt.Sprintf("\n**电量**：%.0f%%", v)
			}
		}
	}
	if j.Geofence != nil && *j.Geofence != "" {
		extra += "\n**围栏**：" + *j.Geofence
	}
	text := fmt.Sprintf("**设备**：%s\n**事件**：%s\n**时间**：%s%s",
		j.DeviceName, label, j.TS.UTC().Format("2006-01-02 15:04:05 UTC"), extra)
	return notify.Message{
		Type: j.AlertType, Severity: j.Severity, Title: "设备告警 · " + label,
		Text: text, Device: j.DeviceName, TS: j.TS,
	}
}

// deliverWebPush fans a tenant-scoped webpush channel out to every browser
// subscription of that tenant's users, pruning subscriptions the push service has
// dropped (404/410). It reports success if at least one push landed (or there were
// none to send), so a single dead endpoint doesn't wedge the delivery ledger.
func (c *consumer) deliverWebPush(ctx context.Context, j store.DeliveryJob, msg notify.Message) error {
	subs, err := c.st.PushSubsForTenant(ctx, j.TenantID)
	if err != nil {
		return err
	}
	if len(subs) == 0 {
		return nil
	}
	payload := composeWebPushPayload(j, msg)
	var sent int
	var lastErr error
	for _, sub := range subs {
		serr := notify.SendWebPush(ctx, notify.PushSub{Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, payload)
		switch {
		case serr == nil:
			sent++
		case errors.Is(serr, notify.ErrPushGone):
			if e := c.st.DeletePushSubByEndpoint(ctx, sub.Endpoint); e != nil {
				c.log.Warn("prune push sub", "err", e)
			}
		default:
			lastErr = serr
		}
	}
	if sent == 0 && lastErr != nil {
		return lastErr
	}
	return nil
}

// composeWebPushPayload renders the JSON the service worker turns into a notification.
func composeWebPushPayload(j store.DeliveryJob, msg notify.Message) []byte {
	body := fmt.Sprintf("%s · %s", j.DeviceName, j.TS.Local().Format("01-02 15:04"))
	b, _ := json.Marshal(map[string]any{
		"title":    msg.Title,
		"body":     body,
		"severity": msg.Severity,
		"tag":      fmt.Sprintf("alert-%d", j.AlertID),
		"ts":       j.TS.Unix(),
	})
	return b
}

// runOfflineSweeper periodically flips silently-dead devices offline and alerts on
// the transition — a backstop for disconnects that never delivered a last-will.
func (c *consumer) runOfflineSweeper(ctx context.Context) {
	if c.cfg.OfflineAfter <= 0 {
		return
	}
	interval := c.cfg.OfflineAfter / 3
	if interval < 30*time.Second {
		interval = 30 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			trans, err := c.st.MarkStaleOffline(ctx, c.cfg.OfflineAfter)
			if err != nil {
				c.log.Error("offline sweep", "err", err)
				continue
			}
			// Self-heal: clear stuck offline alerts for devices that are back online
			// (e.g. recovered via telemetry without a clean reconnect).
			if n, rerr := c.st.ResolveOnlineOfflineAlerts(ctx); rerr != nil {
				c.log.Error("resolve online offline-alerts", "err", rerr)
			} else if n > 0 {
				c.log.Info("auto-resolved offline alerts for online devices", "n", n)
			}
			for _, d := range trans {
				_ = livefeed.Publish(ctx, c.rdb, livefeed.Event{
					Ev: "status", Tenant: d.TenantID, Device: d.UUID, SN: d.SN, Online: false,
				})
				c.raiseOfflineAlert(ctx, store.DeviceRef{ID: d.ID, TenantID: d.TenantID, UUID: d.UUID, SN: d.SN}, d.SN)
			}
		}
	}
}

// runCommandExpirer periodically ages out 'sent' commands that were never acked,
// so the UI can show 超时/离线 instead of a permanent "已下发".
func (c *consumer) runCommandExpirer(ctx context.Context) {
	if c.cfg.CommandTimeout <= 0 {
		return
	}
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if n, err := c.st.ExpireStaleCommands(ctx, c.cfg.CommandTimeout); err != nil {
				c.log.Error("command expirer", "err", err)
			} else if n > 0 {
				c.log.Info("commands timed out", "n", n)
			}
		}
	}
}

func (c *consumer) resolve(ctx context.Context, sn string) (store.DeviceRef, bool) {
	c.mu.RLock()
	ref, ok := c.cache[sn]
	c.mu.RUnlock()
	if ok {
		return ref, true
	}
	ref, err := c.st.DeviceBySN(ctx, sn)
	if err != nil {
		return store.DeviceRef{}, false
	}
	c.mu.Lock()
	c.cache[sn] = ref
	c.mu.Unlock()
	return ref, true
}

// recordDiscovery logs an unregistered SN seen on the broker for manual confirmation.
func (c *consumer) recordDiscovery(ctx context.Context, sn, leaf string, payload []byte) {
	var lat, lon *float64
	if leaf == "location" {
		var p locationPayload
		if json.Unmarshal(payload, &p) == nil && p.Fix != "none" && p.Fix != "" {
			lat, lon = &p.Lat, &p.Lon
		}
	}
	topic := c.cfg.TopicBase + "/" + sn + "/" + leaf
	if err := c.st.RecordDiscovery(ctx, sn, topic, lat, lon); err != nil {
		c.log.Error("record discovery", "sn", sn, "err", err)
	}
}

func (c *consumer) handle(ctx context.Context, topic string, payload []byte, retained bool) {
	// topic = <root>/<cluster>/<sn>/<leaf...>, e.g. dev/ml307a_gsln/<sn>/config/reported.
	// Parse prefix-agnostically so any model cluster works. leaf keeps any trailing "/".
	parts := strings.SplitN(topic, "/", 4)
	if len(parts) < 4 {
		return
	}
	base := parts[0] + "/" + parts[1]
	sn, leaf := parts[2], parts[3]

	// Only device→server (uplink) leaves are ours to process. The ingest subscribes to
	// the whole dev/# tree, which ALSO carries the server's own downlink — "cmd" and
	// "config". We must ignore those (and any unknown leaf): otherwise every command we
	// send (e.g. gpsdiag polled by the UI) would come back to us and falsely mark an
	// offline device online / bump last_seen. cmd/ack and config/reported ARE uplink.
	switch leaf {
	case "location", "status", "telemetry", "locinfo", "config/reported", "cmd/ack":
		// uplink — handled below
	default:
		return // "cmd", "config" (downlink) or unknown → not device liveness, ignore
	}

	ref, ok := c.resolve(ctx, sn)
	if !ok {
		if !retained {
			c.recordDiscovery(ctx, sn, leaf, payload)
		}
		return
	}
	// Record the cluster this device currently publishes under (live uplink only), so
	// downlink commands reach it even after a device migrates to its own model cluster.
	if !retained {
		if err := c.st.SetTopicBase(ctx, ref.ID, base); err != nil {
			c.log.Warn("set topic base", "sn", sn, "err", err)
		}
	}
	// Retained messages are the broker replaying a device's last-known value on every
	// (re)subscribe — NOT proof it is alive now. Never let them bump liveness/presence,
	// or a powered-off device's retained locinfo/telemetry would falsely mark it online
	// on each ingest reconnect. Only reconcile persisted state (config/reported).
	if retained {
		if leaf == "config/reported" {
			c.onReported(ctx, ref, payload)
		}
		return
	}
	// Any inbound message proves the device is alive, so refresh its liveness. Skip
	// "location" (onLocation→UpdateLastFix already does it) and "status" (onStatus owns
	// presence authoritatively, incl. the LWT offline). This keeps a no-GPS device that
	// only sends telemetry from being falsely swept offline.
	if leaf != "location" && leaf != "status" {
		if err := c.st.MarkSeen(ctx, ref.ID); err != nil {
			c.log.Warn("mark seen", "sn", sn, "err", err)
		}
	}
	switch leaf {
	case "location":
		c.onLocation(ctx, ref, sn, payload)
	case "status":
		c.onStatus(ctx, ref, sn, payload)
	case "telemetry":
		c.onTelemetry(ctx, ref, sn, payload)
	case "config/reported":
		c.onReported(ctx, ref, payload)
	case "cmd/ack":
		c.onCmdAck(ctx, ref, payload)
	case "locinfo":
		c.onLocinfo(ctx, ref, sn, payload)
	default:
	}
}

func (c *consumer) onLocation(ctx context.Context, ref store.DeviceRef, sn string, payload []byte) {
	var p locationPayload
	if err := json.Unmarshal(payload, &p); err != nil || p.TS <= 0 {
		return
	}
	if p.Fix == "none" || p.Fix == "" {
		return // drift point — never persisted
	}
	// The device-reported epoch is the hypertable partition key. A wildly wrong device
	// clock (unset RTC → 1970, or a far-future value) would create absurd chunks and skew
	// every time-ordered query. Clamp an implausible timestamp to server time.
	ts := time.Unix(p.TS, 0).UTC()
	now := time.Now().UTC()
	if ts.Before(time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)) || ts.After(now.Add(48*time.Hour)) {
		ts = now
	}
	if err := c.st.InsertFix(ctx, store.Fix{
		DeviceID: ref.ID, TenantID: ref.TenantID, TS: ts, Fix: p.Fix,
		Lat: p.Lat, Lon: p.Lon, Alt: p.Alt, Spd: p.Spd, Cog: p.Cog,
		Sat: p.Sat, Hdop: p.Hdop, Ag: p.Ag,
	}); err != nil {
		c.log.Error("ingest insert fix", "sn", sn, "err", err)
		return
	}
	if err := c.st.UpdateLastFix(ctx, ref.ID, ts, p.Lat, p.Lon, p.Fix); err != nil {
		c.log.Error("ingest last fix", "sn", sn, "err", err)
	}
	_ = livefeed.Publish(ctx, c.rdb, livefeed.Event{
		Ev: "fix", Tenant: ref.TenantID, Device: ref.UUID, SN: sn,
		Lat: p.Lat, Lon: p.Lon, TS: ts.Unix(), Cog: p.Cog, Spd: p.Spd, Alt: p.Alt,
		Online: true, FixType: p.Fix,
	})
	c.evaluateGeofences(ctx, ref, sn, p)
	c.checkArmedMovement(ctx, ref, sn, p)
}

const armedSpeedMinKmh = 5.0 // an armed asset moving faster than this triggers a theft alert

// checkArmedMovement raises an anti-theft alert when an armed device is moving.
func (c *consumer) checkArmedMovement(ctx context.Context, ref store.DeviceRef, sn string, p locationPayload) {
	if p.Spd < armedSpeedMinKmh {
		return
	}
	armed, err := c.st.IsArmed(ctx, ref.ID)
	if err != nil || !armed {
		return
	}
	id, created, err := c.st.CreateMovementAlert(ctx, ref.TenantID, ref.ID, p.Lat, p.Lon, p.Spd)
	if err != nil || !created {
		return
	}
	_ = livefeed.Publish(ctx, c.rdb, livefeed.Event{
		Ev: "alert", Tenant: ref.TenantID, Device: ref.UUID, SN: sn, Lat: p.Lat, Lon: p.Lon, TS: p.TS,
		AlertID: id, AlertType: "movement", Severity: "critical",
		Message: fmt.Sprintf("%s 移动报警（%.0f km/h）", sn, p.Spd),
	})
}

// geofenceScheduleActive reports whether a fence's active-window schedule includes
// "now". Schedule JSON: {"tz":"Asia/Shanghai","windows":[{"days":[1,2,3,4,5],"start":"08:00","end":"18:00"}]}
// (days 0=Sun..6=Sat; a window may cross midnight). Empty schedule = always active.
func geofenceScheduleActive(raw []byte) bool {
	if len(raw) == 0 {
		return true
	}
	var sch struct {
		Tz      string `json:"tz"`
		Windows []struct {
			Days  []int  `json:"days"`
			Start string `json:"start"`
			End   string `json:"end"`
		} `json:"windows"`
	}
	if json.Unmarshal(raw, &sch) != nil || len(sch.Windows) == 0 {
		return true
	}
	loc, err := time.LoadLocation(sch.Tz)
	if err != nil || sch.Tz == "" {
		loc = time.Local
	}
	now := time.Now().In(loc)
	cur := now.Hour()*60 + now.Minute()
	dow := int(now.Weekday())
	for _, w := range sch.Windows {
		if len(w.Days) > 0 && !containsInt(w.Days, dow) {
			continue
		}
		s, e := hhmmToMin(w.Start), hhmmToMin(w.End)
		if s < 0 || e < 0 {
			continue
		}
		inWindow := false
		if s <= e {
			inWindow = cur >= s && cur < e
		} else {
			inWindow = cur >= s || cur < e
		}
		if inWindow {
			return true
		}
	}
	return false
}

func containsInt(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func hhmmToMin(s string) int {
	var h, m int
	if _, err := fmt.Sscanf(s, "%d:%d", &h, &m); err != nil {
		return -1
	}
	if h < 0 || h > 23 || m < 0 || m > 59 {
		return -1
	}
	return h*60 + m
}

// evaluateGeofences checks all applicable fences for this fix and emits enter/exit
// alerts on committed transitions. Low-quality fixes are skipped to avoid jitter.
func (c *consumer) evaluateGeofences(ctx context.Context, ref store.DeviceRef, sn string, p locationPayload) {
	if p.Hdop > 5 || p.Sat < 4 {
		return
	}
	evals, err := c.st.ApplicableGeofences(ctx, ref.ID, ref.TenantID, p.Lat, p.Lon)
	if err != nil {
		c.log.Error("geofence eval", "sn", sn, "err", err)
		return
	}
	fixTime := time.Unix(p.TS, 0)
	for _, e := range evals {
		newInside := e.InsideRaw
		if e.PrevInside != nil && e.NearBoundary {
			newInside = *e.PrevInside // hysteresis band: hold previous state
		}
		if e.PrevInside == nil {
			_ = c.st.SaveGeofenceState(ctx, e.ID, ref.ID, newInside) // establish baseline, no alert
			continue
		}
		dwell := 0
		if e.DwellS != nil {
			dwell = *e.DwellS
		}
		transition := newInside != *e.PrevInside
		var event string
		if transition {
			_ = c.st.SaveGeofenceState(ctx, e.ID, ref.ID, newInside) // resets since + alerted
			event = "exit"
			if newInside {
				event = "enter"
				// Dwell-gated enter: don't alert on the entering fix; a later fix
				// (still inside past dwell_s) fires it via the stable-state branch.
				if dwell > 0 {
					continue
				}
			}
		} else {
			// Stable inside: fire the deferred dwell enter alert once dwell has elapsed.
			if !(newInside && dwell > 0 && !e.Alerted && e.Since != nil && fixTime.Sub(*e.Since) >= time.Duration(dwell)*time.Second) {
				continue
			}
			event = "enter"
		}
		// Schedule gate: outside the active window, suppress the alert (state still tracked).
		if !geofenceScheduleActive(e.Schedule) {
			continue
		}
		if e.Trigger != "both" && e.Trigger != event {
			continue
		}
		alertID, created, aerr := c.st.CreateGeofenceAlert(ctx, ref.TenantID, ref.ID, e.ID, event, e.Name, p.Lat, p.Lon)
		if aerr != nil {
			c.log.Error("geofence alert", "sn", sn, "err", aerr)
			continue
		}
		if event == "enter" && dwell > 0 {
			_ = c.st.MarkGeofenceAlerted(ctx, e.ID, ref.ID)
		}
		if !created {
			continue
		}
		label := "离开"
		if event == "enter" {
			label = "进入"
		}
		_ = livefeed.Publish(ctx, c.rdb, livefeed.Event{
			Ev: "alert", Tenant: ref.TenantID, Device: ref.UUID, SN: sn,
			Lat: p.Lat, Lon: p.Lon, TS: p.TS,
			AlertID: alertID, AlertType: "geofence_" + event, Severity: "warning",
			Message: fmt.Sprintf("%s %s围栏「%s」", sn, label, e.Name),
		})
	}
}

func (c *consumer) onStatus(ctx context.Context, ref store.DeviceRef, sn string, payload []byte) {
	var p statusPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return
	}
	prev, existed, err := c.st.SetOnlineReturningPrev(ctx, ref.ID, p.Online)
	if err != nil {
		c.log.Error("ingest set online", "sn", sn, "err", err)
	}
	// Reflect the current GNSS fix state so the UI shows "no fix / re-acquiring"
	// promptly, instead of the last successful fix lingering (device only reports a
	// location when it HAS a fix). The last position/ts are left untouched.
	if p.Gfix != "" {
		if e := c.st.SetCurrentFix(ctx, ref.ID, p.Gfix); e != nil {
			c.log.Warn("set current fix", "sn", sn, "err", e)
		}
	}
	_ = livefeed.Publish(ctx, c.rdb, livefeed.Event{
		Ev: "status", Tenant: ref.TenantID, Device: ref.UUID, SN: sn, Online: p.Online, FixType: p.Gfix,
	})
	// Immediate offline alert on an online->offline transition (graceful disconnect /
	// last-will). Silent deaths that never send an LWT are caught by the sweeper.
	if existed && prev && !p.Online {
		c.raiseOfflineAlert(ctx, ref, sn)
	}
	// On reconnect (offline->online), clear the stuck offline alert(s) so it doesn't
	// linger in the open count after the device is back.
	if existed && !prev && p.Online {
		if n, e := c.st.ClearOfflineAlerts(ctx, ref.ID); e != nil {
			c.log.Warn("clear offline alerts", "sn", sn, "err", e)
		} else if n > 0 {
			c.log.Info("device back online, cleared offline alerts", "sn", sn, "n", n)
		}
	}
}

func (c *consumer) raiseOfflineAlert(ctx context.Context, ref store.DeviceRef, sn string) {
	id, created, err := c.st.CreateOfflineAlert(ctx, ref.TenantID, ref.ID)
	if err != nil || !created {
		return
	}
	_ = livefeed.Publish(ctx, c.rdb, livefeed.Event{
		Ev: "alert", Tenant: ref.TenantID, Device: ref.UUID, SN: sn,
		AlertID: id, AlertType: "offline", Severity: "warning",
		Message: fmt.Sprintf("%s 已离线", sn),
	})
}

func (c *consumer) onTelemetry(ctx context.Context, ref store.DeviceRef, sn string, payload []byte) {
	// Firmware reports battery as a raw pack voltage (mV); map it to SOC% so the
	// column the UI reads is meaningful and low-battery alerting can work.
	var t struct {
		IMEI  string `json:"imei"`
		ICCID string `json:"iccid"`
		Vbat  *int   `json:"vbat"`
		Gfix  string `json:"gfix"` // current GNSS fix state: none|2d|3d (firmware sends it here, not on /status)
	}
	_ = json.Unmarshal(payload, &t)

	// Reflect the CURRENT GNSS fix state so the UI stops showing a stale "3D 卫星" once
	// the device loses its fix (it only sends a `location` message when it HAS a fix, so
	// last_fix_type would otherwise linger). The last position/ts are left untouched.
	if t.Gfix != "" {
		if err := c.st.SetCurrentFix(ctx, ref.ID, t.Gfix); err != nil {
			c.log.Warn("set current fix", "sn", sn, "err", err)
		}
		_ = livefeed.Publish(ctx, c.rdb, livefeed.Event{
			Ev: "status", Tenant: ref.TenantID, Device: ref.UUID, SN: sn, Online: true, FixType: t.Gfix,
		})
	}

	var batteryPct *int
	if t.Vbat != nil && *t.Vbat > 0 {
		pct := socFromMillivolts(*t.Vbat)
		batteryPct = &pct
	}
	// Store raw telemetry keyed at receive time (firmware telemetry lacks a ts field in P0).
	_ = c.st.InsertTelemetry(ctx, ref.ID, ref.TenantID, time.Now().UTC(), batteryPct, payload)

	if batteryPct != nil {
		prev, err := c.st.SetLastBatteryReturningPrev(ctx, ref.ID, *batteryPct)
		if err != nil {
			c.log.Error("ingest set battery", "sn", sn, "err", err)
		} else {
			c.maybeLowBatteryAlert(ctx, ref, sn, prev, *batteryPct)
		}
	}

	// Capture the device IMEI reported here (firmware publishes it on the telemetry topic).
	if t.IMEI != "" {
		_ = c.st.SetIMEIIfEmpty(ctx, ref.ID, t.IMEI)
	}
	// Keep the SIM ICCID on the device row in sync (follows the inserted card).
	if t.ICCID != "" {
		_ = c.st.SetICCID(ctx, ref.ID, t.ICCID)
	}
}

// maybeLowBatteryAlert fires only on the crossing into the low band (prev unknown
// or above threshold), so a device sitting low doesn't re-alert every sample.
func (c *consumer) maybeLowBatteryAlert(ctx context.Context, ref store.DeviceRef, sn string, prev *int, pct int) {
	thr := c.cfg.LowBatteryPct
	if thr <= 0 || pct > thr {
		return
	}
	if prev != nil && *prev <= thr {
		return // already in the low band; not a new crossing
	}
	id, created, err := c.st.CreateBatteryAlert(ctx, ref.TenantID, ref.ID, pct)
	if err != nil || !created {
		return
	}
	_ = livefeed.Publish(ctx, c.rdb, livefeed.Event{
		Ev: "alert", Tenant: ref.TenantID, Device: ref.UUID, SN: sn,
		AlertID: id, AlertType: "low_battery", Severity: "warning",
		Message: fmt.Sprintf("%s 电量低（%d%%）", sn, pct),
	})
}

// socFromMillivolts maps a single-cell Li-ion pack voltage (mV) to an approximate
// state-of-charge percentage via a piecewise-linear discharge curve, clamped 0..100.
func socFromMillivolts(mv int) int {
	curve := [...][2]int{
		{4200, 100}, {4100, 95}, {4000, 88}, {3900, 78}, {3850, 70},
		{3800, 62}, {3750, 55}, {3700, 47}, {3650, 38}, {3600, 30},
		{3500, 18}, {3400, 10}, {3300, 5}, {3200, 2}, {3000, 0},
	}
	if mv >= curve[0][0] {
		return 100
	}
	last := curve[len(curve)-1]
	if mv <= last[0] {
		return 0
	}
	for i := 0; i < len(curve)-1; i++ {
		hi, lo := curve[i], curve[i+1]
		if mv <= hi[0] && mv >= lo[0] {
			frac := float64(mv-lo[0]) / float64(hi[0]-lo[0])
			return lo[1] + int(frac*float64(hi[1]-lo[1])+0.5)
		}
	}
	return 0
}

func (c *consumer) onReported(ctx context.Context, ref store.DeviceRef, payload []byte) {
	var p reportedPayload
	if err := json.Unmarshal(payload, &p); err != nil || p.TS <= 0 {
		return
	}
	_ = c.st.UpsertReported(ctx, ref.ID, store.DeviceConfig{
		TS: p.TS, Loc: p.Loc, Status: p.Status, Move: p.Move, Agnss: p.Agnss,
		PM: p.PM, Wake: p.Wake, W0: p.W0, W1: p.W1, Log: p.Log,
	})
	// the device's applied_ts confirms every config push with ts <= it
	_ = c.st.ConfirmConfigPushes(ctx, ref.ID, p.TS)
}

// onLocinfo stores the latest cell/wifi auxiliary-positioning detail, and — when
// the device has no GNSS fix — resolves an approximate position via AMap LBS.
func (c *consumer) onLocinfo(ctx context.Context, ref store.DeviceRef, sn string, payload []byte) {
	var m struct {
		Src string `json:"src"`
		TS  int64  `json:"ts"`
		Req string `json:"req"`
	}
	if err := json.Unmarshal(payload, &m); err != nil || m.Src == "" {
		return
	}
	_ = c.st.UpsertLocinfo(ctx, ref.ID, m.Src, m.TS, payload)

	// Reply to a manual cell locate: hand the raw scan to the waiting API handler
	// via locreq:<req>, which owns resolution + the HTTP response for cell.
	if m.Req != "" && m.Src == "cell" {
		if err := c.rdb.Publish(ctx, "locreq:"+m.Req, payload).Err(); err != nil {
			c.log.Warn("locreq publish", "sn", sn, "req", m.Req, "err", err)
		}
		return
	}

	if c.amap == nil {
		return
	}
	// Decide whether ingest resolves + broadcasts:
	//  - manual WiFi (req set): yes — the API returned 202 pending and is no longer
	//    waiting, so ingest owns the late result (broadcast tagged with req).
	//  - automatic fallback (no req): yes when the device lacks a GNSS fix and we're
	//    not throttled (quota guard).
	manualWifi := m.Req != "" // src is wifi here (cell returned above)
	if !manualWifi {
		if lbs.HasFix(payload) || !c.lbsAllowed(ref.ID) {
			return
		}
	}
	// Only the automatic fallback (no GNSS, guarded above) may update the device's
	// primary position; a manual WiFi locate is an overlay and must not bump GPS.
	// Run in its own goroutine: lbs.Resolve does a blocking ~6s AMap HTTP call, and paho
	// dispatches handlers serially (OrderMatters), so calling it inline stalls the entire
	// ingest pipeline for every device behind it. ctx is the long-lived Run context and
	// payload is paho's per-message buffer (fresh per Publish), so both are safe to capture.
	// (Mirrors the existing `go c.pushSeed` decoupling.)
	go c.resolveAndPublishLBS(ctx, ref, sn, m.Src, m.TS, m.Req, !manualWifi, payload)
}

// resolveAndPublishLBS resolves a scan via AMap and broadcasts the resulting fix.
// req is the locate correlation id (empty for the automatic fallback path) so the
// frontend can match a late WiFi result to the request that triggered it.
func (c *consumer) resolveAndPublishLBS(ctx context.Context, ref store.DeviceRef, sn, src string, scanTS int64, req string, updatePrimary bool, payload []byte) {
	res, err := lbs.Resolve(ctx, c.amap, c.st, ref, "", src, updatePrimary, payload)
	if err != nil {
		c.log.Debug("lbs resolve", "sn", sn, "src", src, "err", err)
		return
	}
	ts := scanTS
	if ts <= 0 {
		ts = time.Now().Unix()
	}
	_ = livefeed.Publish(ctx, c.rdb, livefeed.Event{
		Ev: "fix", Tenant: ref.TenantID, Device: ref.UUID, SN: sn,
		Lat: res.Lat, Lon: res.Lon, TS: ts, Online: true, FixType: "lbs", Req: req,
		Radius: float64(res.Radius),
	})
	c.log.Info("lbs fix", "sn", sn, "src", src, "lat", res.Lat, "lon", res.Lon, "radius", res.Radius)

	// Close the loop: on the automatic no-GNSS fallback (updatePrimary), feed the
	// resolved WGS-84 point back to the device as an AGNSS reference-location seed so
	// its first GNSS fix comes faster. Skipped for manual overlays (updatePrimary=false).
	// Runs in its own goroutine: pushSeed does a QoS1 Publish+wait, and blocking here
	// (inside the paho message-handler goroutine) would stall PUBACK routing / ingest.
	if updatePrimary {
		go c.pushSeed(sn, res)
	}
}

// pushSeed sends the resolved approximate WGS-84 position to the device as an AGNSS
// reference-location seed ({"cmd":"seed",...} on .../cmd). Best-effort: a failed push
// only means a slightly slower TTFF and never blocks ingest. res is AMap's WGS-84
// output (already converted from GCJ-02), which is the datum the GNSS engine expects.
func (c *consumer) pushSeed(sn string, res *amap.Result) {
	if c.pub == nil || res == nil {
		return
	}
	// Per-device server-side kill switch: when seed injection is disabled, never push a
	// reference location — used to isolate GNSS "won't fix" issues (a wrong LBS prior can
	// poison the solution). Fail-open (push) only if the lookup errors.
	if en, err := c.st.SeedEnabledBySN(context.Background(), sn); err == nil && !en {
		return
	}
	// Guard against degenerate coordinates that would poison the seed.
	if res.Lat < -90 || res.Lat > 90 || res.Lon < -180 || res.Lon > 180 ||
		(res.Lat == 0 && res.Lon == 0) {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"cmd": "seed",
		"lat": res.Lat,
		"lon": res.Lon,
		"r":   res.Radius,
		"ts":  time.Now().Unix(),
	})
	if err != nil {
		return
	}
	// Address the device's current cluster (falls back to default) so migrated devices
	// still receive the seed downlink.
	base := c.cfg.TopicBase
	if b, err := c.st.TopicBaseBySN(context.Background(), sn); err == nil && b != "" {
		base = b
	}
	tok := c.pub.Publish(broker.Topic(base, sn, "cmd"), 1, false, payload)
	if !tok.WaitTimeout(5*time.Second) || tok.Error() != nil {
		c.log.Warn("seed push", "sn", sn, "err", tok.Error())
		return
	}
	c.log.Info("seed pushed", "sn", sn, "lat", res.Lat, "lon", res.Lon, "r", res.Radius)
}

// lbsAllowed enforces a per-device minimum interval between automatic LBS lookups.
func (c *consumer) lbsAllowed(deviceID int64) bool {
	c.lbsMu.Lock()
	defer c.lbsMu.Unlock()
	now := time.Now()
	if last, ok := c.lastLBS[deviceID]; ok && now.Sub(last) < lbsMinInterval {
		return false
	}
	c.lastLBS[deviceID] = now
	return true
}

// onCmdAck consumes cmd/ack ({"cmd","ok",...}) and resolves the matching command.
// An ack with NO "ok" field is a progress report (e.g. the OTA worker's stage/percent
// updates: {"cmd":"ota","stage":"begin"} / {"stage":"dl","pct":40}); it records the
// latest payload but keeps the command open, so a mid-flight stage no longer marks the
// whole command failed. Only a definitive ok:true (done) / ok:false (error) resolves it.
func (c *consumer) onCmdAck(ctx context.Context, ref store.DeviceRef, payload []byte) {
	var a struct {
		Cmd string `json:"cmd"`
		Ok  *bool  `json:"ok"`
	}
	if err := json.Unmarshal(payload, &a); err != nil || a.Cmd == "" {
		return
	}
	if a.Ok == nil {
		_ = c.st.UpdateCommandProgress(ctx, ref.ID, a.Cmd, payload)
		return
	}
	_ = c.st.ResolveCommandAck(ctx, ref.ID, a.Cmd, *a.Ok, payload)
}
