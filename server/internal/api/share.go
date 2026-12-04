package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/store"
)

func randToken() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// createShare mints a read-only share link for a device. Minting a public link is a
// mutating, externally-visible action, so it needs write permission — not just device
// read access (which viewers have).
func (s *Server) createShare(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	filter := tenantFilter(p)
	uuid := chi.URLParam(r, "id")
	if _, err := s.st.GetDevice(r.Context(), filter, uuid); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "device not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	id, err := s.st.DeviceIDByUUID(r.Context(), filter, uuid)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	var req struct {
		Hours int `json:"hours"`
	}
	if !decode(w, r, &req) {
		return
	}
	hours := req.Hours
	if hours <= 0 {
		hours = 24
	}
	if hours > 720 {
		hours = 720 // 30 days cap
	}
	tok, err := randToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token gen failed")
		return
	}
	expiresAt := time.Now().Add(time.Duration(hours) * time.Hour)
	if err := s.st.CreateShare(r.Context(), id, tok, expiresAt, p.UserID); err != nil {
		writeErr(w, http.StatusInternalServerError, "create failed")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"token": tok, "expires_at": expiresAt})
}

func (s *Server) listShares(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	filter := tenantFilter(p)
	id, err := s.st.DeviceIDByUUID(r.Context(), filter, chi.URLParam(r, "id"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	links, err := s.st.ListSharesForDevice(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": links})
}

func (s *Server) revokeShare(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	err := s.st.RevokeShare(r.Context(), tenantFilter(p), chi.URLParam(r, "token"))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "share not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "revoke failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// publicShare is unauthenticated: it resolves a valid token to the device's latest
// read-only position (name + coords + address + freshness).
func (s *Server) publicShare(w http.ResponseWriter, r *http.Request) {
	id, name, ok, err := s.st.ShareTarget(r.Context(), chi.URLParam(r, "token"))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	if !ok {
		writeErr(w, http.StatusNotFound, "分享链接无效或已过期")
		return
	}
	out := map[string]any{"name": name}
	if snap, serr := s.st.LatestSnapshot(r.Context(), id); serr == nil {
		out["lat"] = snap.Lat
		out["lon"] = snap.Lon
		out["ts"] = snap.TS
		out["online"] = snap.Online
		out["fix"] = snap.Fix
		if s.amap != nil && (snap.Lat != 0 || snap.Lon != 0) {
			if addr, aerr := s.amap.ReverseGeocode(r.Context(), snap.Lat, snap.Lon); aerr == nil && addr != "" {
				out["address"] = addr
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}
