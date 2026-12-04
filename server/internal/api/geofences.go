package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/store"
)

func (s *Server) listGeofences(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	filter := tenantFilter(p)
	if dev := r.URL.Query().Get("device"); dev != "" {
		gs, err := s.st.GeofencesForDevice(r.Context(), filter, dev)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device not found")
			return
		}
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "query failed")
			return
		}
		writeJSON(w, http.StatusOK, gs)
		return
	}
	gs, err := s.st.ListGeofences(r.Context(), filter)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, gs)
}

type createGeofenceReq struct {
	Name     string          `json:"name"`
	Kind     string          `json:"kind"`    // circle | polygon
	Trigger  string          `json:"trigger"` // enter | exit | both
	TenantID string          `json:"tenant_id"`
	DeviceID string          `json:"device_id"` // uuid; optional
	GroupID  string          `json:"group_id"`  // uuid; optional
	Center   *[2]float64     `json:"center"`    // [lon,lat]
	RadiusM  *float64        `json:"radius_m"`
	Polygon  [][2]float64    `json:"polygon"`  // [[lon,lat],...]
	DwellS   *int            `json:"dwell_s"`  // enter-alert dwell in seconds (nil/0 = immediate)
	Schedule json.RawMessage `json:"schedule"` // active-window schedule (nil = always)
}

func (s *Server) createGeofence(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req createGeofenceReq
	if !decode(w, r, &req) {
		return
	}
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	if req.Trigger != "enter" && req.Trigger != "exit" && req.Trigger != "both" {
		req.Trigger = "both"
	}

	tenantID, ok := s.resolveTenant(w, r, p, req.TenantID)
	if !ok {
		return
	}
	scope := &tenantID

	in := store.GeofenceInput{TenantID: tenantID, Name: req.Name, Kind: req.Kind, Trigger: req.Trigger, DwellS: req.DwellS, Schedule: req.Schedule}
	switch req.Kind {
	case "circle":
		if req.Center == nil || req.RadiusM == nil || *req.RadiusM <= 0 {
			writeErr(w, http.StatusBadRequest, "circle needs center and positive radius_m")
			return
		}
		in.Center = req.Center
		in.RadiusM = req.RadiusM
	case "polygon":
		if len(req.Polygon) < 3 {
			writeErr(w, http.StatusBadRequest, "polygon needs at least 3 points")
			return
		}
		in.Polygon = req.Polygon
	default:
		writeErr(w, http.StatusBadRequest, "kind must be circle or polygon")
		return
	}

	if req.DeviceID != "" {
		id, err := s.st.DeviceIDByUUID(r.Context(), scope, req.DeviceID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "unknown device")
			return
		}
		in.DeviceID = &id
	} else if req.GroupID != "" {
		id, err := s.st.GroupIDByUUID(r.Context(), scope, req.GroupID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "unknown group")
			return
		}
		in.GroupID = &id
	}

	g, err := s.st.CreateGeofence(r.Context(), in)
	if err != nil {
		// Don't echo the raw DB error to the client (schema/table names leak).
		s.log.Error("create geofence", "err", err)
		writeErr(w, http.StatusInternalServerError, "create failed")
		return
	}
	if in.DeviceID != nil {
		g.DeviceUUID = &req.DeviceID
	}
	if in.GroupID != nil {
		g.GroupUUID = &req.GroupID
	}
	writeJSON(w, http.StatusCreated, g)
}

func (s *Server) deleteGeofence(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	err := s.st.DeleteGeofence(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "geofence not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) toggleGeofence(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	err := s.st.SetGeofenceEnabled(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), req.Enabled)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "geofence not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "update failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"enabled": req.Enabled})
}
