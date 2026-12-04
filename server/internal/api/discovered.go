package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/store"
)

func (s *Server) listDiscovered(w http.ResponseWriter, r *http.Request) {
	ds, err := s.st.ListDiscovered(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": ds})
}

type approveDiscoveredReq struct {
	TenantID string `json:"tenant_id"`
	Name     string `json:"name"`
	Scenario string `json:"scenario"`
	GroupID  string `json:"group_id"`
}

func (s *Server) approveDiscovered(w http.ResponseWriter, r *http.Request) {
	sn := chi.URLParam(r, "sn")
	var req approveDiscoveredReq
	if !decode(w, r, &req) {
		return
	}
	if req.TenantID == "" {
		writeErr(w, http.StatusBadRequest, "tenant_id required")
		return
	}
	tenantID, err := s.st.TenantIDByUUID(r.Context(), req.TenantID)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "unknown tenant")
		return
	}
	if over, limit, qerr := s.st.QuotaExceeded(r.Context(), tenantID, "devices"); qerr == nil && over {
		writeErr(w, http.StatusForbidden, fmt.Sprintf("设备数量已达套餐上限（%d 台）", limit))
		return
	}
	var groupID *int64
	if req.GroupID != "" {
		gid, gerr := s.st.GroupIDByUUID(r.Context(), &tenantID, req.GroupID)
		if gerr != nil {
			writeErr(w, http.StatusBadRequest, "unknown group")
			return
		}
		groupID = &gid
	}
	d, err := s.st.CreateDevice(r.Context(), tenantID, groupID, sn, req.Name, "", req.Scenario)
	if err != nil {
		writeErr(w, http.StatusConflict, "device already exists or create failed")
		return
	}
	if err := s.st.DeleteDiscovered(r.Context(), sn); err != nil {
		s.log.Warn("delete discovered after approve", "sn", sn, "err", err)
	}
	writeJSON(w, http.StatusCreated, d)
}

func (s *Server) ignoreDiscovered(w http.ResponseWriter, r *http.Request) {
	err := s.st.IgnoreDiscovered(r.Context(), chi.URLParam(r, "sn"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "ignore failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
