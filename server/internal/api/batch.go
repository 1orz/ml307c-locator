package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/auth"
)

var batchActions = map[string]bool{"arm": true, "disarm": true, "reboot": true, "delete": true, "locate": true}

// batchDevices applies one action to a list of devices, returning a per-device
// result so the UI can show 成功/失败 counts. Tenant-scoped. Every action except
// "locate" requires write permission (locate is read-only, allowed for viewers).
func (s *Server) batchDevices(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	action := chi.URLParam(r, "action")
	if !batchActions[action] {
		writeErr(w, http.StatusBadRequest, "unknown batch action")
		return
	}
	if action != "locate" && !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		DeviceIDs []string `json:"device_ids"`
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.DeviceIDs) == 0 {
		writeErr(w, http.StatusBadRequest, "device_ids required")
		return
	}
	filter := tenantFilter(p)
	scope := deviceScopeUser(p)
	results := make([]otaResult, 0, len(req.DeviceIDs))
	for _, uuid := range req.DeviceIDs {
		if ok, _ := s.st.CanAccessDevice(r.Context(), filter, scope, uuid); !ok {
			results = append(results, otaResult{ID: uuid, OK: false, Error: "无权访问该设备"})
			continue
		}
		if err := s.applyBatchAction(r.Context(), filter, uuid, action); err != nil {
			results = append(results, otaResult{ID: uuid, OK: false, Error: err.Error()})
		} else {
			results = append(results, otaResult{ID: uuid, OK: true})
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}

func (s *Server) applyBatchAction(ctx context.Context, filter *int64, uuid, action string) error {
	switch action {
	case "arm":
		return s.st.SetArmed(ctx, filter, uuid, true)
	case "disarm":
		return s.st.SetArmed(ctx, filter, uuid, false)
	case "delete":
		return s.st.DeleteDevice(ctx, filter, uuid)
	case "reboot":
		return s.publishSimpleCmd(ctx, filter, uuid, "reboot")
	case "locate":
		// Nudge a fresh cell scan; ingest resolves it to an LBS fix asynchronously
		// and broadcasts the position. Works regardless of GNSS availability.
		return s.publishSimpleCmd(ctx, filter, uuid, "cellinfo")
	default:
		return fmt.Errorf("unknown action %q", action)
	}
}

// publishSimpleCmd records + publishes a no-argument downlink command to one device.
func (s *Server) publishSimpleCmd(ctx context.Context, filter *int64, uuid, cmd string) error {
	d, err := s.st.GetDevice(ctx, filter, uuid)
	if err != nil {
		return err
	}
	id, err := s.st.DeviceIDByUUID(ctx, filter, uuid)
	if err != nil {
		return err
	}
	payload := mustJSON(map[string]any{"cmd": cmd})
	if _, err := s.st.InsertCommand(ctx, id, cmd, payload); err != nil {
		return err
	}
	if s.pub == nil {
		return errors.New("消息服务不可用")
	}
	return s.pub.PublishCmd(d.SN, payload)
}
