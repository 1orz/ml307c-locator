package api

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/apperr"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/lbs"
	"github.com/ml307c/locsrv/internal/store"
)

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	ds, err := s.st.ListDevices(r.Context(), tenantFilter(p), deviceScopeUser(p))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, ds)
}

func (s *Server) getDevice(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	d, err := s.st.GetDevice(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	writeJSON(w, http.StatusOK, d)
}

type createDeviceReq struct {
	SN       string `json:"sn"`
	Name     string `json:"name"`
	IMEI     string `json:"imei"`
	Scenario string `json:"scenario"`
	TenantID string `json:"tenant_id"` // uuid; required for superadmin
	GroupID  string `json:"group_id"`  // uuid; optional
}

func (s *Server) createDevice(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req createDeviceReq
	if !decode(w, r, &req) {
		return
	}
	if req.SN == "" {
		writeErr(w, http.StatusBadRequest, "sn required")
		return
	}
	var tenantID int64
	if p.IsSuper() {
		if req.TenantID == "" {
			writeErr(w, http.StatusBadRequest, "tenant_id required")
			return
		}
		id, err := s.st.TenantIDByUUID(r.Context(), req.TenantID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "unknown tenant")
			return
		}
		tenantID = id
	} else {
		if p.TenantID == nil {
			writeErr(w, http.StatusForbidden, "no tenant")
			return
		}
		tenantID = *p.TenantID
	}
	over, limit, qerr := s.st.QuotaExceeded(r.Context(), tenantID, "devices")
	if qerr != nil {
		// Fail-open (allow the create) but log — previously a quota-query error silently
		// skipped enforcement with no trace.
		s.log.Warn("device quota check failed; allowing create", "tenant", tenantID, "err", qerr)
	} else if over {
		writeErr(w, http.StatusForbidden, fmt.Sprintf("设备数量已达套餐上限（%d 台），请升级套餐或联系管理员", limit))
		return
	}
	var groupID *int64
	if req.GroupID != "" {
		gid, err := s.st.GroupIDByUUID(r.Context(), &tenantID, req.GroupID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "unknown group")
			return
		}
		groupID = &gid
	}
	d, err := s.st.CreateDevice(r.Context(), tenantID, groupID, req.SN, req.Name, req.IMEI, req.Scenario)
	if err != nil {
		writeErr(w, http.StatusConflict, "sn already exists or create failed")
		return
	}
	writeJSON(w, http.StatusCreated, d)
}

func (s *Server) updateDevice(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		Name      string  `json:"name"`
		Scenario  string  `json:"scenario"`
		IMEI      string  `json:"imei"`
		GroupID   string  `json:"group_id"` // uuid; "" clears the group
		Owner     *string `json:"owner"`
		Contact   *string `json:"contact"`
		Plate     *string `json:"plate"`
		Driver    *string `json:"driver"`
		Icon      *string `json:"icon"`
		Note      *string `json:"note"`
		SimExpiry *string `json:"sim_expiry"`
	}
	if !decode(w, r, &req) {
		return
	}
	var groupID *int64
	if req.GroupID != "" {
		gid, err := s.st.GroupIDByUUID(r.Context(), tenantFilter(p), req.GroupID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "unknown group")
			return
		}
		groupID = &gid
	}
	err := s.st.UpdateDevice(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), store.DeviceUpdate{
		Name: req.Name, Scenario: req.Scenario, IMEI: req.IMEI, GroupID: groupID,
		Owner: req.Owner, Contact: req.Contact, Plate: req.Plate, Driver: req.Driver,
		Icon: req.Icon, Note: req.Note, SimExpiry: req.SimExpiry,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "update failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteDevice(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	err := s.st.DeleteDevice(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) arm(w http.ResponseWriter, r *http.Request)    { s.setArmed(w, r, true) }
func (s *Server) disarm(w http.ResponseWriter, r *http.Request) { s.setArmed(w, r, false) }

func (s *Server) setArmed(w http.ResponseWriter, r *http.Request, armed bool) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	err := s.st.SetArmed(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), armed)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "update failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"armed": armed})
}

func (s *Server) getConfig(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	cfg, err := s.st.GetConfig(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	confirmed := cfg.Desired != nil && cfg.Reported != nil && cfg.Reported.TS >= cfg.Desired.TS
	writeJSON(w, http.StatusOK, map[string]any{
		"desired": cfg.Desired, "reported": cfg.Reported, "confirmed": confirmed,
	})
}

// configHistory lists config pushes for a device with their confirm status.
func (s *Server) configHistory(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	id, err := s.st.DeviceIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	items, err := s.st.ListConfigPushes(r.Context(), id, parseIntDefault(r.URL.Query().Get("limit"), 50))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// deviceLocinfo returns the latest cell/wifi auxiliary-positioning detail.
func (s *Server) deviceLocinfo(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	id, err := s.st.DeviceIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	items, err := s.st.ListLocinfo(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// deviceSnapshot returns the latest realtime telemetry for the map info bubble:
// position, altitude, speed, heading, satellites, fix type, battery, cell signal,
// and SIM identity (iccid/imsi/msisdn) from the newest telemetry sample.
func (s *Server) deviceSnapshot(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	id, err := s.st.DeviceIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	out := map[string]any{}
	var lastSeenUnix int64
	if snap, serr := s.st.LatestSnapshot(r.Context(), id); serr == nil {
		if snap.LastSeen != nil {
			lastSeenUnix = *snap.LastSeen
		}
		out["ts"] = snap.TS
		out["fix"] = snap.Fix
		out["lat"] = snap.Lat
		out["lon"] = snap.Lon
		out["alt"] = snap.Alt
		out["spd"] = snap.Spd
		out["cog"] = snap.Cog
		out["sat"] = snap.Sat
		out["hdop"] = snap.Hdop
		out["online"] = snap.Online
		out["battery"] = snap.Battery
		out["last_seen"] = snap.LastSeen // unix seconds of last contact (any message)
		// Best-effort reverse geocode of the latest position (grid-cached to bound quota).
		if s.amap != nil && (snap.Lat != 0 || snap.Lon != 0) {
			if addr, aerr := s.amap.ReverseGeocode(r.Context(), snap.Lat, snap.Lon); aerr == nil && addr != "" {
				out["address"] = addr
			}
		}
	}
	if items, lerr := s.st.ListLocinfo(r.Context(), id); lerr == nil {
		for _, it := range items {
			if it.Src != "cell" {
				continue
			}
			if rsrp, rssi, ok := primaryCellSignal(it.Payload); ok {
				out["rsrp"] = rsrp
				out["rssi"] = rssi
			}
			break
		}
	}
	if ti, ok, _ := s.st.LatestTelemetry(r.Context(), id); ok {
		if ti.Uptime != nil {
			out["uptime"] = *ti.Uptime // seconds since boot
		}
		if ti.FW != "" {
			out["fw"] = ti.FW
		}
		// SIM card identity as last reported by the device.
		if ti.ICCID != "" {
			out["iccid"] = ti.ICCID
		}
		if ti.IMSI != "" {
			out["imsi"] = ti.IMSI
		}
		if ti.MSISDN != "" {
			out["msisdn"] = ti.MSISDN
		}
		// 电源状态：运行档位(power_mode 0-3) + 生效的省电策略(pm_profile/wake/w0/w1)，
		// 并在休眠(P1/P2)时给出下次唤醒时间(next_wake, unix 秒)供前端倒计时。
		// lpm=模组硬件低功耗进入累计次数(+MLPMENTER)，作为"真休眠"佐证(递增即真睡)。
		if ti.LPM != nil {
			out["lpm"] = *ti.LPM
		}
		if ti.PM != nil {
			out["power_mode"] = *ti.PM
			if rep := s.st.ReadReportedByID(r.Context(), id); rep != nil {
				if rep.PM != nil {
					out["pm_profile"] = *rep.PM
				}
				if rep.Wake != nil {
					out["wake"] = *rep.Wake
				}
				if rep.W0 != nil {
					out["w0"] = *rep.W0
				}
				if rep.W1 != nil {
					out["w1"] = *rep.W1
				}
				if *ti.PM == 1 || *ti.PM == 2 {
					// 优先用固件上报的精确下次唤醒(nwk)；缺失时(如时段休眠期设备静默)回落到
					// 服务端按 profile 的估算。
					if ti.NWK != nil && *ti.NWK > 0 {
						out["next_wake"] = *ti.NWK
					} else if nw := nextWakeEpoch(rep.PM, rep.Wake, rep.W0, rep.W1, lastSeenUnix); nw > 0 {
						out["next_wake"] = nw
					}
				}
			}
		}
	}
	if _, revertAt, _ := s.st.TrackModeOf(r.Context(), id); revertAt != nil {
		out["track_until"] = revertAt.Unix() // high-frequency tracking active until this unix ts
	}
	writeJSON(w, http.StatusOK, out)
}

// primaryCellSignal extracts the serving cell's RSRP/RSSI (dBm) from a locinfo payload.
func primaryCellSignal(payload []byte) (rsrp, rssi int, ok bool) {
	var p struct {
		Cells []struct {
			Pri  bool `json:"pri"`
			RSRP int  `json:"rsrp"`
			RSSI int  `json:"rssi"`
		} `json:"cells"`
	}
	if json.Unmarshal(payload, &p) != nil || len(p.Cells) == 0 {
		return 0, 0, false
	}
	c := p.Cells[0]
	for _, cell := range p.Cells {
		if cell.Pri {
			c = cell
			break
		}
	}
	return c.RSRP, c.RSSI, true
}

// locate deadlines per source. Cell scan is synchronous on the device (fast);
// WiFi turns the radio off to scan then reconnects, which takes much longer.
const locateCellDeadline = 10 * time.Second

// deviceLocate triggers a fresh cell/WiFi scan on the device and resolves the
// position via AMap LBS, correlating the reply by a server-generated request id
// (req). It NEVER returns a stale row: if no reply tagged with this req arrives in
// time, it reports a timeout (cell) or accepts the request as pending (WiFi, whose
// late result is delivered over the realtime stream tagged with the same req).
//
// Flow: subscribe to locreq:<req> → publish {"cmd":..,"req":..} → wait. ingest
// publishes the device's matching locinfo payload to that channel (see onLocinfo).
func (s *Server) deviceLocate(w http.ResponseWriter, r *http.Request) {
	if s.amap == nil {
		writeAppErr(w, apperr.LBSNotConfigured)
		return
	}
	if s.pub == nil {
		writeAppErr(w, apperr.BrokerUnavailable)
		return
	}
	if s.rdb == nil {
		writeAppErr(w, apperr.Internal.WithDetail("redis client unavailable for locate correlation"))
		return
	}
	p, _ := auth.FromContext(r.Context())
	uuid := chi.URLParam(r, "id")
	// authorise + ensure the device is visible to this caller's tenant
	if _, err := s.st.DeviceIDByUUID(r.Context(), tenantFilter(p), uuid); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeAppErr(w, apperr.DeviceNotFound)
			return
		}
		writeAppErr(w, apperr.DBError.WithDetail("auth device: %v", err))
		return
	}
	ref, err := s.st.DeviceRefByUUID(r.Context(), uuid)
	if err != nil {
		writeAppErr(w, apperr.DBError.WithDetail("device ref: %v", err))
		return
	}
	// 休眠中拒绝定位请求(会下发 cellinfo/wifiscan)：设备睡着时应先唤醒；否则命令只会
	// 排到下个汇报窗口才处理、本次请求必然超时。
	if deviceSleeping(r.Context(), s.st, ref.ID) {
		writeAppErr(w, apperr.InvalidParam.WithMessage("设备处于休眠模式，请先点\"唤醒\"再定位"))
		return
	}

	src := r.URL.Query().Get("src")
	if src == "" {
		src = "cell"
	}
	if src != "cell" && src != "wifi" {
		writeAppErr(w, apperr.InvalidParam.WithMessage("src 只能为 cell 或 wifi"))
		return
	}

	req, err := newReqID()
	if err != nil {
		writeAppErr(w, apperr.Internal.WithDetail("nonce: %v", err))
		return
	}

	// WiFi scan turns the radio off, scans, then reconnects — tens of seconds, well
	// beyond a reasonable HTTP wait. Issue the command and accept it as pending; the
	// late result is resolved + broadcast by ingest, tagged with this req (the UI
	// correlates it on the realtime stream). Cell scan is fast, so we wait inline.
	if src == "wifi" {
		payload := mustJSON(map[string]any{"cmd": "wifiscan", "req": req})
		if _, ierr := s.st.InsertCommand(r.Context(), ref.ID, "wifiscan", payload); ierr != nil {
			s.log.Warn("locate record command", "sn", ref.SN, "err", ierr)
		}
		if perr := s.pub.PublishCmd(ref.SN, payload); perr != nil {
			writeAppErr(w, apperr.PublishFailed.WithDetail("%v", perr))
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]any{"pending": true, "req": req, "src": src})
		return
	}

	// Cell path: subscribe BEFORE publishing so a fast reply can't slip through.
	sub := s.rdb.Subscribe(r.Context(), "locreq:"+req)
	defer sub.Close()
	ch := sub.Channel()

	payload := mustJSON(map[string]any{"cmd": "cellinfo", "req": req})
	if _, ierr := s.st.InsertCommand(r.Context(), ref.ID, "cellinfo", payload); ierr != nil {
		s.log.Warn("locate record command", "sn", ref.SN, "err", ierr) // non-fatal
	}
	if perr := s.pub.PublishCmd(ref.SN, payload); perr != nil {
		writeAppErr(w, apperr.PublishFailed.WithDetail("%v", perr))
		return
	}

	timer := time.NewTimer(locateCellDeadline)
	defer timer.Stop()

	select {
	case msg := <-ch:
		rawScan := []byte(msg.Payload)
		if scanIsEmpty(rawScan) {
			_ = s.st.InsertLbsLookup(r.Context(), ref.ID, src, false, nil, nil, nil, nil, "设备无扫描数据")
			writeAppErr(w, apperr.NoScanData)
			return
		}
		// Manual locate: updatePrimary=false so 基站/WiFi never bumps the GPS marker.
		// Resolve records the lbs_lookups row itself (success or failure).
		res, rerr := lbs.Resolve(r.Context(), s.amap, s.st, ref, "", src, false, rawScan)
		if rerr != nil {
			writeAppErr(w, apperr.LBSFailed.WithDetail("%v", rerr))
			return
		}
		now := time.Now()
		writeJSON(w, http.StatusOK, map[string]any{
			"lat": res.Lat, "lon": res.Lon, "radius": res.Radius,
			"src": src, "at": now.Unix(), "req": req, "fresh": true,
		})
	case <-timer.C:
		writeAppErr(w, apperr.ScanTimeout.WithDetail("req=%s src=cell no reply within %s", req, locateCellDeadline))
	case <-r.Context().Done():
		return
	}
}

// newReqID returns a 16-char alphanumeric correlation id (URL/JSON-safe, no escaping).
func newReqID() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b), nil
}

// scanIsEmpty reports whether a locinfo payload carries no cells/APs (device
// scanned but found nothing usable for positioning).
func scanIsEmpty(raw []byte) bool {
	var m struct {
		N *int `json:"n"`
	}
	if json.Unmarshal(raw, &m) != nil {
		return false // unparseable: let lbs.Resolve decide
	}
	return m.N != nil && *m.N <= 0
}

// deviceLbsHistory lists recorded 基站/WiFi positioning operations for a device.
func (s *Server) deviceLbsHistory(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	id, err := s.st.DeviceIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	q := r.URL.Query()
	since := parseTimePtr(q.Get("since"))
	until := parseTimePtr(q.Get("until"))
	items, err := s.st.ListLbsLookups(r.Context(), id, since, until, parseIntDefault(q.Get("limit"), 30))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// devicePositions returns the device's latest per-source 基站/WiFi fix (cell/wifi),
// each with its own centre + accuracy radius, for the map's independent overlay
// layers. Coordinates are WGS-84 (like markers/track); the map engine converts them
// client-side. The GPS primary position is served separately via snapshot.
func (s *Server) devicePositions(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	id, err := s.st.DeviceIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	items, err := s.st.LatestLbsBySrc(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// listCommandsHandler lists downlink commands for a device with their ack status.
func (s *Server) listCommandsHandler(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	id, err := s.st.DeviceIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	items, err := s.st.ListCommands(r.Context(), id, parseIntDefault(r.URL.Query().Get("limit"), 50))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

type putConfigReq struct {
	Loc    *int  `json:"loc"`
	Status *int  `json:"status"`
	Move   *bool `json:"move"`
	Agnss  *int  `json:"agnss"`
	PM     *int  `json:"pm"`   // 省电策略 0=常连 1=占空比 2=时段
	Wake   *int  `json:"wake"` // 占空比唤醒周期(s)
	W0     *int  `json:"w0"`   // 时段休眠起(分钟/日)
	W1     *int  `json:"w1"`   // 时段休眠止(分钟/日)
	Log    *int  `json:"log"`  // 串口日志总开关 1=输出 0=静默
}

func (s *Server) putConfig(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req putConfigReq
	if !decode(w, r, &req) {
		return
	}
	filter := tenantFilter(p)
	uuid := chi.URLParam(r, "id")
	d, err := s.st.GetDevice(r.Context(), filter, uuid)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	id, err := s.st.DeviceIDByUUID(r.Context(), filter, uuid)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	prev, _ := s.st.DesiredTS(r.Context(), id)
	ts := nowUnix()
	if prev >= ts {
		ts = prev + 1
	}
	cfg := store.DeviceConfig{TS: ts, Loc: req.Loc, Status: req.Status, Move: req.Move, Agnss: req.Agnss,
		PM: req.PM, Wake: req.Wake, W0: req.W0, W1: req.W1, Log: req.Log}
	if err := s.st.UpsertDesired(r.Context(), id, cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "save failed")
		return
	}
	payload := buildConfigPayload(cfg)
	_ = s.st.InsertConfigPush(r.Context(), id, ts, payload) // log for confirmation tracking
	// Best-effort downlink to the device.
	if s.pub != nil {
		if err := s.pub.PublishConfig(d.SN, payload); err != nil {
			s.log.Warn("config publish failed", "sn", d.SN, "err", err)
		}
	}
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) postCommand(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var raw map[string]json.RawMessage
	if !decode(w, r, &raw) {
		return
	}
	// Whitelist + per-command param validation + per-command role gate. The server
	// publishes only the sanitized payload, never arbitrary client-supplied fields.
	cmd, validated, aerr := validateCommand(p.Role, raw)
	if aerr != nil {
		writeAppErr(w, aerr)
		return
	}
	filter := tenantFilter(p)
	uuid := chi.URLParam(r, "id")
	d, err := s.st.GetDevice(r.Context(), filter, uuid)
	if errors.Is(err, store.ErrNotFound) {
		writeAppErr(w, apperr.DeviceNotFound)
		return
	}
	if err != nil {
		writeAppErr(w, apperr.DBError.WithDetail("get device: %v", err))
		return
	}
	id, err := s.st.DeviceIDByUUID(r.Context(), filter, uuid)
	if err != nil {
		writeAppErr(w, apperr.DBError.WithDetail("device id: %v", err))
		return
	}
	// 休眠神圣：设备处于省电休眠(P1/P2)时，除 wake 外的命令一律拒绝，避免把设备反复吵醒
	// (如卫星详情的 gpsdiag 高频轮询)。需要操作请先点"唤醒"。
	if cmd != "wake" && deviceSleeping(r.Context(), s.st, id) {
		writeAppErr(w, apperr.InvalidParam.WithMessage("设备处于休眠模式，请先点\"唤醒\"再操作"))
		return
	}
	payload := mustJSON(validated)
	cmdID, err := s.st.InsertCommand(r.Context(), id, cmd, payload)
	if err != nil {
		writeAppErr(w, apperr.DBError.WithDetail("record command: %v", err))
		return
	}
	if s.pub == nil {
		writeAppErr(w, apperr.BrokerUnavailable)
		return
	}
	if err := s.pub.PublishCmd(d.SN, payload); err != nil {
		writeAppErr(w, apperr.PublishFailed.WithDetail("%v", err))
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"command_id": cmdID, "cmd": cmd})
}
