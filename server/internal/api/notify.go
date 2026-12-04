package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/notify"
	"github.com/ml307c/locsrv/internal/store"
)

var validSeverity = map[string]bool{"info": true, "warning": true, "critical": true}
var validChannelType = map[string]bool{
	"feishu": true, "webhook": true, "sms": true, "email": true, "webpush": true,
}

// channelNeedsURL reports whether a channel type carries its target in the url field.
func channelNeedsURL(t string) bool { return t == "feishu" || t == "webhook" }

type notifyChannelReq struct {
	Name        string          `json:"name"`
	Type        string          `json:"type"`
	URL         string          `json:"url"`
	Secret      *string         `json:"secret"` // nil = keep existing (update); "" clears
	MinSeverity string          `json:"min_severity"`
	EventTypes  []string        `json:"event_types"`
	Enabled     bool            `json:"enabled"`
	Config      json.RawMessage `json:"config"` // type-specific (sms/email); nil = keep on update
	QuietStart  string          `json:"quiet_start"`
	QuietEnd    string          `json:"quiet_end"`
	QuietTz     string          `json:"quiet_tz"`
	TenantID    string          `json:"tenant_id"` // superadmin: target tenant
}

func (req notifyChannelReq) toInput() store.NotifyChannelInput {
	return store.NotifyChannelInput{
		Name: req.Name, Type: req.Type, URL: req.URL, Secret: req.Secret,
		MinSeverity: req.MinSeverity, EventTypes: normEventTypes(req.EventTypes),
		Enabled: req.Enabled, Config: req.Config,
		QuietStart: req.QuietStart, QuietEnd: req.QuietEnd, QuietTz: req.QuietTz,
	}
}

// normEventTypes returns nil for an empty filter (meaning "all alert types").
func normEventTypes(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	return in
}

func (s *Server) listNotifyChannels(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	cs, err := s.st.ListNotifyChannels(r.Context(), tenantFilter(p))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, cs)
}

func (s *Server) createNotifyChannel(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var req notifyChannelReq
	if !decode(w, r, &req) {
		return
	}
	if !validChannelType[req.Type] {
		writeErr(w, http.StatusBadRequest, "invalid channel type")
		return
	}
	if channelNeedsURL(req.Type) && req.URL == "" {
		writeErr(w, http.StatusBadRequest, "url required")
		return
	}
	if req.Type == "webpush" && !notify.VAPIDEnabled() {
		writeErr(w, http.StatusBadRequest, "web push not configured on server (VAPID keys missing)")
		return
	}
	if req.MinSeverity == "" {
		req.MinSeverity = "warning"
	}
	if !validSeverity[req.MinSeverity] {
		writeErr(w, http.StatusBadRequest, "invalid min_severity")
		return
	}
	if req.Name == "" {
		req.Name = req.Type
	}
	tenantID, ok := s.resolveTenant(w, r, p, req.TenantID)
	if !ok {
		return
	}
	uuid, err := s.st.CreateNotifyChannel(r.Context(), tenantID, req.toInput())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "create failed")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": uuid})
}

func (s *Server) updateNotifyChannel(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var req notifyChannelReq
	if !decode(w, r, &req) {
		return
	}
	if req.MinSeverity != "" && !validSeverity[req.MinSeverity] {
		writeErr(w, http.StatusBadRequest, "invalid min_severity")
		return
	}
	err := s.st.UpdateNotifyChannel(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), req.toInput())
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "channel not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "update failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteNotifyChannel(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	err := s.st.DeleteNotifyChannel(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "channel not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// testNotifyChannel sends a sample notification so the operator can confirm setup.
func (s *Server) testNotifyChannel(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	tgt, err := s.st.NotifyChannelForSend(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "channel not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	msg := notify.Message{
		Type: "test", Severity: "info", Title: "测试通知 · ML307C 定位平台",
		Text: "**这是一条测试通知**\n如果你收到它，说明该通知渠道配置成功。", Device: "—", TS: time.Now(),
	}
	if tgt.Type == "webpush" {
		// Push the test only to the requesting admin's own browser subscriptions.
		subs, err := s.st.PushSubsForUser(ctx, p.UserID)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "lookup failed")
			return
		}
		if len(subs) == 0 {
			writeErr(w, http.StatusBadRequest, "当前浏览器未订阅推送，请先在“系统设置”开启浏览器通知")
			return
		}
		payload, _ := json.Marshal(map[string]any{"title": msg.Title, "body": "测试推送成功", "severity": "info"})
		var lastErr error
		for _, sub := range subs {
			if serr := notify.SendWebPush(ctx, notify.PushSub{Endpoint: sub.Endpoint, P256dh: sub.P256dh, Auth: sub.Auth}, payload); serr != nil {
				lastErr = serr
			}
		}
		if lastErr != nil {
			writeErr(w, http.StatusBadGateway, "发送失败："+lastErr.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
		return
	}
	if serr := notify.Send(ctx, notify.Channel{Type: tgt.Type, URL: tgt.URL, Secret: tgt.Secret, Config: tgt.Config}, msg); serr != nil {
		writeErr(w, http.StatusBadGateway, "发送失败："+serr.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}
