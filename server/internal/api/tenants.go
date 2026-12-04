package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/store"
)

func (s *Server) listTenants(w http.ResponseWriter, r *http.Request) {
	ts, err := s.st.ListTenants(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, ts)
}

func (s *Server) createTenant(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		Plan       string `json:"plan"`
		MaxDevices int    `json:"max_devices"`
		MaxUsers   int    `json:"max_users"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Name == "" {
		writeErr(w, http.StatusBadRequest, "name required")
		return
	}
	t, err := s.st.CreateTenant(r.Context(), req.Name, req.Plan, req.MaxDevices, req.MaxUsers)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "create failed")
		return
	}
	writeJSON(w, http.StatusCreated, t)
}

func (s *Server) updateTenant(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name       string `json:"name"`
		Status     string `json:"status"`
		Plan       string `json:"plan"`
		MaxDevices int    `json:"max_devices"`
		MaxUsers   int    `json:"max_users"`
	}
	if !decode(w, r, &req) {
		return
	}
	err := s.st.UpdateTenant(r.Context(), chi.URLParam(r, "id"), req.Name, req.Status, req.Plan, req.MaxDevices, req.MaxUsers)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "tenant not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "update failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) deleteTenant(w http.ResponseWriter, r *http.Request) {
	err := s.st.DeleteTenant(r.Context(), chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "tenant not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusConflict, "tenant still has devices or delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
