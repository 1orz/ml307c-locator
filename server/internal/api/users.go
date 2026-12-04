package api

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/domain"
	"github.com/ml307c/locsrv/internal/store"
)

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	us, err := s.st.ListUsers(r.Context(), tenantFilter(p))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, us)
}

type createUserReq struct {
	Email    string `json:"email"`
	Password string `json:"password"`
	Name     string `json:"name"`
	Role     string `json:"role"`
	TenantID string `json:"tenant_id"` // tenant uuid; required for superadmin creating tenant users
}

func validRole(role string) bool {
	switch role {
	case domain.RoleSuperadmin, domain.RoleAdmin, domain.RoleOperator, domain.RoleViewer:
		return true
	}
	return false
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var req createUserReq
	if !decode(w, r, &req) {
		return
	}
	if req.Email == "" || req.Password == "" || !validRole(req.Role) {
		writeErr(w, http.StatusBadRequest, "email, password and a valid role are required")
		return
	}
	if err := auth.ValidatePasswordPolicy(req.Password); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	var tenantID *int64
	if p.IsSuper() {
		switch {
		case req.Role == domain.RoleSuperadmin:
			tenantID = nil // platform-level
		case req.TenantID == "":
			writeErr(w, http.StatusBadRequest, "tenant_id required for tenant users")
			return
		default:
			id, err := s.st.TenantIDByUUID(r.Context(), req.TenantID)
			if err != nil {
				writeErr(w, http.StatusBadRequest, "unknown tenant")
				return
			}
			tenantID = &id
		}
	} else {
		// tenant admin: scoped to own tenant, may not mint superadmins
		if req.Role == domain.RoleSuperadmin {
			writeErr(w, http.StatusForbidden, "cannot create superadmin")
			return
		}
		tenantID = p.TenantID
	}

	if tenantID != nil {
		if over, limit, qerr := s.st.QuotaExceeded(r.Context(), *tenantID, "users"); qerr == nil && over {
			writeErr(w, http.StatusForbidden, fmt.Sprintf("用户数量已达套餐上限（%d 个）", limit))
			return
		}
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash failed")
		return
	}
	u, err := s.st.CreateUser(r.Context(), tenantID, req.Email, req.Name, hash, req.Role)
	if err != nil {
		writeErr(w, http.StatusConflict, "email already exists or create failed")
		return
	}
	writeJSON(w, http.StatusCreated, u)
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var req struct {
		Name   string `json:"name"`
		Email  string `json:"email"`
		Role   string `json:"role"`
		Status string `json:"status"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Role != "" {
		if !validRole(req.Role) {
			writeErr(w, http.StatusBadRequest, "invalid role")
			return
		}
		if !p.IsSuper() && req.Role == domain.RoleSuperadmin {
			writeErr(w, http.StatusForbidden, "cannot set superadmin")
			return
		}
	}
	err := s.st.AdminUpdateUser(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), req.Name, req.Email, req.Role, req.Status)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusConflict, "email in use or update failed")
		return
	}
	// Disabling an account or changing its role must take effect promptly: revoke
	// its refresh tokens so it can't keep renewing (access tokens still lapse within
	// AccessTTL). Best-effort — a failure here doesn't undo the update.
	if (req.Status != "" && req.Status != "active") || req.Role != "" {
		if id, e := s.st.UserIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id")); e == nil {
			_ = s.st.RevokeAllRefreshByUser(r.Context(), id)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resetUserPassword(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var req struct {
		NewPassword string `json:"new_password"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := auth.ValidatePasswordPolicy(req.NewPassword); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	id, err := s.st.UserIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash failed")
		return
	}
	if err := s.st.SetUserPasswordByID(r.Context(), id, hash); err != nil {
		writeErr(w, http.StatusInternalServerError, "update failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// getUserDevices returns the device uuids a user is scoped to ([] = unrestricted).
func (s *Server) getUserDevices(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	id, err := s.st.UserIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	ids, err := s.st.ListUserDeviceGrants(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": ids})
}

// setUserDevices replaces a user's device grants (empty = unrestricted / all tenant).
func (s *Server) setUserDevices(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var req struct {
		DeviceIDs []string `json:"device_ids"`
	}
	if !decode(w, r, &req) {
		return
	}
	id, err := s.st.UserIDByUUID(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	if err := s.st.SetUserDeviceGrants(r.Context(), id, tenantFilter(p), req.DeviceIDs); err != nil {
		writeErr(w, http.StatusInternalServerError, "save failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	err := s.st.DeleteUser(r.Context(), tenantFilter(p), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
