package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/store"
)

func (s *Server) listAlerts(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	limit := parseIntDefault(r.URL.Query().Get("limit"), 100)
	as, err := s.st.ListAlerts(r.Context(), tenantFilter(p), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": as})
}

func (s *Server) alertsCount(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	n, err := s.st.CountOpenAlerts(r.Context(), tenantFilter(p))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "count failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"open": n})
}

func (s *Server) ackAlert(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	if err := s.st.AckAlert(r.Context(), tenantFilter(p), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "alert not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "ack failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ackAllAlerts marks every open alert in the tenant scope as acknowledged — the
// 告警中心 "全部标记已处理" bulk action. Requires write permission; returns the count.
func (s *Server) ackAllAlerts(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	n, err := s.st.AckOpenAlerts(r.Context(), tenantFilter(p))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "ack failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int64{"cleared": n})
}

// patchAlert applies triage changes: assign to self / unassign, add a note, or snooze.
func (s *Server) patchAlert(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	id, err := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid id")
		return
	}
	var req struct {
		Note       *string `json:"note"`
		SnoozeMin  *int    `json:"snooze_min"`
		AssignSelf bool    `json:"assign_self"`
		Unassign   bool    `json:"unassign"`
	}
	if !decode(w, r, &req) {
		return
	}
	u := store.AlertUpdate{Note: req.Note, SnoozeMin: req.SnoozeMin}
	if req.AssignSelf {
		if p.UserID <= 0 { // API-key principal has no user row to assign to
			writeErr(w, http.StatusBadRequest, "assign_self requires a user session")
			return
		}
		uid := p.UserID
		u.Assign = true
		u.AssigneeID = &uid
	} else if req.Unassign {
		u.Assign = true
	}
	if err := s.st.UpdateAlert(r.Context(), tenantFilter(p), id, u); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "alert not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "update failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
