package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/store"
)

func (s *Server) listGroups(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	gs, err := s.st.ListGroups(r.Context(), tenantFilter(p))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, gs)
}

func (s *Server) createGroup(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		Name     string  `json:"name"`
		ParentID *string `json:"parent_id"`
		TenantID string  `json:"tenant_id"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	tenantID, ok := s.resolveTenant(w, r, p, req.TenantID)
	if !ok {
		return
	}
	g, err := s.st.CreateGroup(r.Context(), tenantID, req.Name, req.ParentID)
	if err != nil {
		writeErr(w, http.StatusConflict, "group exists or create failed")
		return
	}
	writeJSON(w, http.StatusCreated, g)
}

// updateGroup renames and/or re-parents a group (nesting).
func (s *Server) updateGroup(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		Name     string  `json:"name"`
		ParentID *string `json:"parent_id"` // nil = clear parent (top level)
	}
	if !decode(w, r, &req) {
		return
	}
	err := s.st.UpdateGroup(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), req.Name, req.ParentID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "group not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteGroup(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	err := s.st.DeleteGroup(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "group not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// resolveTenant returns the concrete tenant id to operate on: the body's tenant
// uuid for a superadmin, otherwise the caller's own tenant.
func (s *Server) resolveTenant(w http.ResponseWriter, r *http.Request, p auth.Principal, bodyTenantUUID string) (int64, bool) {
	if p.IsSuper() {
		if bodyTenantUUID == "" {
			writeErr(w, http.StatusBadRequest, "tenant_id required")
			return 0, false
		}
		id, err := s.st.TenantIDByUUID(r.Context(), bodyTenantUUID)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "unknown tenant")
			return 0, false
		}
		return id, true
	}
	if p.TenantID == nil {
		writeErr(w, http.StatusForbidden, "no tenant")
		return 0, false
	}
	return *p.TenantID, true
}
