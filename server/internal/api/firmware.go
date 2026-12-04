package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/apperr"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/store"
)

// versionCmp compares dotted-numeric versions: -1 (a<b), 0 (equal), 1 (a>b).
// Ties on numeric segments fall back to a plain string comparison.
func versionCmp(a, b string) int {
	as := strings.Split(a, ".")
	bs := strings.Split(b, ".")
	n := len(as)
	if len(bs) > n {
		n = len(bs)
	}
	for i := 0; i < n; i++ {
		var ai, bi int
		if i < len(as) {
			ai, _ = strconv.Atoi(strings.TrimSpace(as[i]))
		}
		if i < len(bs) {
			bi, _ = strconv.Atoi(strings.TrimSpace(bs[i]))
		}
		if ai != bi {
			if ai < bi {
				return -1
			}
			return 1
		}
	}
	return strings.Compare(a, b)
}

// ---- firmware release registry ----

func (s *Server) listFirmwareReleases(w http.ResponseWriter, r *http.Request) {
	rs, err := s.st.ListFirmwareReleases(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": rs})
}

func (s *Server) createFirmwareRelease(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var req struct {
		Version string `json:"version"`
		Model   string `json:"model"`
		URL     string `json:"url"`
		MD5     string `json:"md5"`
		Note    string `json:"note"`
	}
	if !decode(w, r, &req) {
		return
	}
	req.Version = strings.TrimSpace(req.Version)
	req.Model = strings.TrimSpace(req.Model)
	req.URL = strings.TrimSpace(req.URL)
	if req.Version == "" || req.URL == "" {
		writeAppErr(w, apperr.MissingField.WithMessage("需要版本号和下载地址"))
		return
	}
	if req.Model == "" {
		writeAppErr(w, apperr.MissingField.WithMessage("需要型号(model)，如 ML307A-GSLN / ML307C-GC，防止跨型号误刷"))
		return
	}
	if !strings.HasPrefix(req.URL, "http://") && !strings.HasPrefix(req.URL, "https://") {
		writeAppErr(w, apperr.InvalidParam.WithMessage("下载地址需为完整的 http(s):// 地址"))
		return
	}
	uuid, err := s.st.CreateFirmwareRelease(r.Context(), req.Version, req.Model, req.URL, req.MD5, req.Note, p.UserID)
	if err != nil {
		writeErr(w, http.StatusConflict, "版本号已存在或创建失败")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": uuid})
}

func (s *Server) deleteFirmwareRelease(w http.ResponseWriter, r *http.Request) {
	err := s.st.DeleteFirmwareRelease(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "版本不存在")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- upgrade console ----

// firmwareVersions returns the fw-version -> device-count distribution for the tenant.
func (s *Server) firmwareVersions(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	vs, err := s.st.FirmwareVersions(r.Context(), tenantFilter(p))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": vs})
}

// deviceUpgradeList returns each device's OTA state for the system-upgrade console.
func (s *Server) deviceUpgradeList(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	ds, err := s.st.DeviceUpgradeList(r.Context(), tenantFilter(p), deviceScopeUser(p))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": ds})
}

// setDeviceModel tags a device with its variant model (e.g. ML307A-GSLN), which
// gates OTA so a build for another model can never be pushed to it.
func (s *Server) setDeviceModel(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		Model string `json:"model"`
	}
	if !decode(w, r, &req) {
		return
	}
	req.Model = strings.TrimSpace(req.Model)
	if req.Model == "" {
		writeAppErr(w, apperr.MissingField.WithMessage("需要 model"))
		return
	}
	err := s.st.SetDeviceModel(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), req.Model)
	if errors.Is(err, store.ErrNotFound) {
		writeAppErr(w, apperr.DeviceNotFound)
		return
	}
	if err != nil {
		writeAppErr(w, apperr.DBError.WithDetail("%v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// setDeviceSeed toggles server-side AGNSS seed (reference-location) injection for a
// device. Disabling stops the server pushing LBS-derived priors to the GNSS engine —
// used to isolate "won't fix despite good signal" (a wrong prior can poison the solution).
func (s *Server) setDeviceSeed(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Enabled == nil {
		writeAppErr(w, apperr.MissingField.WithMessage("需要 enabled"))
		return
	}
	err := s.st.SetSeedEnabled(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), *req.Enabled)
	if errors.Is(err, store.ErrNotFound) {
		writeAppErr(w, apperr.DeviceNotFound)
		return
	}
	if err != nil {
		writeAppErr(w, apperr.DBError.WithDetail("%v", err))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seed_enabled": *req.Enabled})
}

// otaResult is one device's outcome in a batch OTA push.
type otaResult struct {
	ID    string `json:"id"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// pushOTAToDevice resolves the release, guards against downgrade (device already on
// an equal-or-newer version), and sends the ota command to one device in tenant scope.
func (s *Server) pushOTAToDevice(ctx context.Context, filter *int64, uuid, version, url, releaseModel string, allowDowngrade bool) *apperr.E {
	d, err := s.st.GetDevice(ctx, filter, uuid)
	if errors.Is(err, store.ErrNotFound) {
		return apperr.DeviceNotFound
	}
	if err != nil {
		return apperr.DBError.WithDetail("get device: %v", err)
	}
	// Model isolation: never push a firmware built for another model (would brick the
	// device). Both sides must be tagged and match; unknown model is refused, not guessed.
	if d.Model == "" {
		return apperr.InvalidParam.WithMessage("设备型号未知，请先设置该设备型号(如 ML307A-GSLN)后再升级")
	}
	if releaseModel == "" {
		return apperr.InvalidParam.WithMessage("该固件未标注型号，不能升级；请为固件补标型号")
	}
	if releaseModel != d.Model {
		return apperr.InvalidParam.WithMessage("型号不匹配：设备为 " + d.Model + "，固件为 " + releaseModel + "，禁止跨型号升级")
	}
	id, err := s.st.DeviceIDByUUID(ctx, filter, uuid)
	if err != nil {
		return apperr.DBError.WithDetail("device id: %v", err)
	}
	// Skip the downgrade/repeat guard for an explicit rollback.
	if !allowDowngrade {
		if ti, found, ferr := s.st.LatestTelemetry(ctx, id); ferr == nil && found && ti.FW != "" {
			if versionCmp(version, ti.FW) <= 0 {
				return apperr.InvalidParam.WithMessage("设备当前为 " + ti.FW + "，不能降级或重复升级")
			}
		}
	}
	payload := mustJSON(map[string]any{"cmd": "ota", "url": url, "ver": version})
	if _, err := s.st.InsertCommand(ctx, id, "ota", payload); err != nil {
		return apperr.DBError.WithDetail("record command: %v", err)
	}
	if s.pub == nil {
		return apperr.BrokerUnavailable
	}
	if err := s.pub.PublishCmd(d.SN, payload); err != nil {
		return apperr.PublishFailed.WithDetail("%v", err)
	}
	return nil
}

// pushOTA upgrades a single device to a registered version (POST /devices/{id}/ota).
func (s *Server) pushOTA(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		Version string `json:"version"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Version == "" {
		writeAppErr(w, apperr.MissingField.WithMessage("需要 version"))
		return
	}
	url, rmodel, err := s.st.FirmwareReleaseByVersion(r.Context(), req.Version)
	if errors.Is(err, store.ErrNotFound) {
		writeAppErr(w, apperr.NotFound.WithMessage("版本不存在"))
		return
	}
	if err != nil {
		writeAppErr(w, apperr.DBError.WithDetail("%v", err))
		return
	}
	if aerr := s.pushOTAToDevice(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), req.Version, url, rmodel, false); aerr != nil {
		writeAppErr(w, aerr)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true})
}

// pushOTABatch upgrades many devices to one version (POST /firmware/ota), returning
// a per-device result so the UI can show 成功 / 跳过(降级) / 失败.
func (s *Server) pushOTABatch(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		Version        string   `json:"version"`
		DeviceIDs      []string `json:"device_ids"`
		GroupID        string   `json:"group_id"`        // gray-release: target a whole group
		Percent        int      `json:"percent"`         // gray-release: roll out to this % of targets (0/100 = all)
		AllowDowngrade bool     `json:"allow_downgrade"` // rollback: bypass the downgrade guard
	}
	if !decode(w, r, &req) {
		return
	}
	filter := tenantFilter(p)
	scope := deviceScopeUser(p)

	// Resolve the target device list: explicit ids, else all devices in the group.
	ids := req.DeviceIDs
	if len(ids) == 0 && req.GroupID != "" {
		gids, gerr := s.st.DeviceUUIDsInGroup(r.Context(), filter, req.GroupID)
		if gerr != nil {
			writeAppErr(w, apperr.DBError.WithDetail("%v", gerr))
			return
		}
		ids = gids
	}
	if req.Version == "" || len(ids) == 0 {
		writeAppErr(w, apperr.MissingField.WithMessage("需要 version 和 device_ids 或 group_id"))
		return
	}
	// Gray-release sampling: keep the first ceil(n*percent/100) devices.
	if req.Percent > 0 && req.Percent < 100 {
		n := (len(ids)*req.Percent + 99) / 100
		if n < 1 {
			n = 1
		}
		ids = ids[:n]
	}
	url, rmodel, err := s.st.FirmwareReleaseByVersion(r.Context(), req.Version)
	if errors.Is(err, store.ErrNotFound) {
		writeAppErr(w, apperr.NotFound.WithMessage("版本不存在"))
		return
	}
	if err != nil {
		writeAppErr(w, apperr.DBError.WithDetail("%v", err))
		return
	}
	results := make([]otaResult, 0, len(ids))
	for _, id := range ids {
		if ok, _ := s.st.CanAccessDevice(r.Context(), filter, scope, id); !ok {
			results = append(results, otaResult{ID: id, OK: false, Error: "无权访问该设备"})
			continue
		}
		if aerr := s.pushOTAToDevice(r.Context(), filter, id, req.Version, url, rmodel, req.AllowDowngrade); aerr != nil {
			results = append(results, otaResult{ID: id, OK: false, Error: aerr.Message})
		} else {
			results = append(results, otaResult{ID: id, OK: true})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
