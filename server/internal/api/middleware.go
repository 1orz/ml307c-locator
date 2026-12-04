package api

import (
	"crypto/subtle"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/domain"
)

// cors permits the configured origins (or any, in dev) using bearer-token auth.
func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		allow := ""
		switch {
		case len(s.cfg.CORSOrigins) == 0:
			allow = "*"
		case slices.Contains(s.cfg.CORSOrigins, origin):
			allow = origin
		}
		if allow != "" {
			w.Header().Set("Access-Control-Allow-Origin", allow)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET,POST,PATCH,PUT,DELETE,OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization,Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// authenticate validates the bearer access token and attaches the principal.
// Alternatively an X-API-Key header carrying the configured static key grants
// superadmin scope for scripts/automation (no password login, no token expiry);
// audit records those writes with a NULL actor.
func (s *Server) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if k := r.Header.Get("X-API-Key"); k != "" {
			// Length gate keeps a missing/weak API_KEY config from ever matching.
			if len(s.cfg.APIKey) >= 32 && subtle.ConstantTimeCompare([]byte(k), []byte(s.cfg.APIKey)) == 1 {
				p := auth.Principal{Role: domain.RoleSuperadmin, UserUUID: "api-key"}
				next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
				return
			}
			// Failed key attempts are otherwise invisible (audit only records
			// successful writes) — log them so brute-forcing leaves a trace.
			s.log.Warn("rejected api key", "ip", clientIP(r), "path", r.URL.Path)
			writeErr(w, http.StatusUnauthorized, "invalid api key")
			return
		}
		h := r.Header.Get("Authorization")
		token, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || token == "" {
			writeErr(w, http.StatusUnauthorized, "missing bearer token")
			return
		}
		p, err := s.issuer.Parse(token)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "invalid token")
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithPrincipal(r.Context(), p)))
	})
}

// audit records every successful authenticated write (POST/PUT/PATCH/DELETE) with
// the acting user, path and source IP. Reads are skipped. Best-effort: a logging
// failure never affects the response.
func (s *Server) audit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
			next.ServeHTTP(w, r)
			return
		}
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		p, ok := auth.FromContext(r.Context())
		if !ok {
			return
		}
		st := ww.Status()
		if st == 0 {
			st = http.StatusOK
		}
		if st < 200 || st >= 400 {
			return // only record successful mutations
		}
		_ = s.st.InsertAudit(r.Context(), p.TenantID, p.UserID, r.Method, r.URL.Path, st, clientIP(r))
	})
}

func (s *Server) requireSuper(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.FromContext(r.Context())
		if !p.IsSuper() {
			writeErr(w, http.StatusForbidden, "superadmin only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requireUserManager(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.FromContext(r.Context())
		if !p.CanManageUsers() {
			writeErr(w, http.StatusForbidden, "admin only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// tenantFilter returns the tenant scope for queries: nil for superadmin (all),
// otherwise the principal's tenant id.
func tenantFilter(p auth.Principal) *int64 {
	if p.IsSuper() {
		return nil
	}
	return p.TenantID
}

// deviceScopeUser returns the user id used to enforce per-device grants, or nil for
// a superadmin (never device-restricted). A user with no grant rows is unrestricted.
func deviceScopeUser(p auth.Principal) *int64 {
	if p.IsSuper() {
		return nil
	}
	uid := p.UserID
	return &uid
}

// authzDevice gates every /devices/{id}/* endpoint: the device must be in the
// caller's tenant and pass their per-device grants, else 404 (not "forbidden", to
// avoid leaking existence). Centralised here so individual handlers stay simple.
func (s *Server) authzDevice(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := auth.FromContext(r.Context())
		uuid := chi.URLParam(r, "id")
		ok, err := s.st.CanAccessDevice(r.Context(), tenantFilter(p), deviceScopeUser(p), uuid)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "authz failed")
			return
		}
		if !ok {
			writeErr(w, http.StatusNotFound, "device not found")
			return
		}
		next.ServeHTTP(w, r)
	})
}
