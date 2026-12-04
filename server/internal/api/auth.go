package api

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/store"
)

type loginReq struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type tokenReq struct {
	RefreshToken string `json:"refresh_token"`
}

type userView struct {
	ID       string  `json:"id"`
	Email    string  `json:"email"`
	Name     string  `json:"name"`
	Role     string  `json:"role"`
	TenantID *string `json:"tenant_id,omitempty"`
}

type authResp struct {
	AccessToken  string    `json:"access_token"`
	ExpiresAt    time.Time `json:"expires_at"`
	RefreshToken string    `json:"refresh_token"`
	User         userView  `json:"user"`
}

func principalOf(c *store.Credential) auth.Principal {
	return auth.Principal{
		UserID: c.ID, UserUUID: c.UUID, Role: c.Role,
		TenantID: c.TenantID, TenantUUID: c.TenantUUID,
	}
}

func viewOf(c *store.Credential) userView {
	return userView{ID: c.UUID, Email: c.Email, Name: c.Name, Role: c.Role, TenantID: c.TenantUUID}
}

func (s *Server) issueTokens(w http.ResponseWriter, r *http.Request, c *store.Credential) {
	p := principalOf(c)
	access, exp, err := s.issuer.Issue(p)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token issue failed")
		return
	}
	refresh, hash, err := auth.NewRefreshToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token issue failed")
		return
	}
	if err := s.st.StoreRefresh(r.Context(), c.ID, hash, time.Now().Add(s.cfg.RefreshTTL)); err != nil {
		writeErr(w, http.StatusInternalServerError, "token store failed")
		return
	}
	writeJSON(w, http.StatusOK, authResp{
		AccessToken: access, ExpiresAt: exp, RefreshToken: refresh, User: viewOf(c),
	})
}

// clientIP returns the request's source address (RealIP middleware has already
// normalised RemoteAddr from proxy headers), stripped of any port.
func clientIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

func loginFailKeys(ip, email string) (emailKey, ipKey string) {
	return "loginfail:e:" + strings.ToLower(email) + ":" + ip, "loginfail:i:" + ip
}

// loginBlocked reports whether login attempts from this ip/email are currently
// throttled, and if so a Retry-After hint. No-op (never blocks) without Redis.
func (s *Server) loginBlocked(ctx context.Context, ip, email string) (bool, time.Duration) {
	if s.rdb == nil || s.cfg.LoginMaxFails <= 0 {
		return false, 0
	}
	emailKey, ipKey := loginFailKeys(ip, email)
	ec, _ := s.rdb.Get(ctx, emailKey).Int()
	ic, _ := s.rdb.Get(ctx, ipKey).Int()
	if ec >= s.cfg.LoginMaxFails || ic >= s.cfg.LoginMaxFails*5 {
		ttl, err := s.rdb.TTL(ctx, emailKey).Result()
		if err != nil || ttl <= 0 {
			ttl = s.cfg.LoginLockWindow
		}
		return true, ttl
	}
	return false, 0
}

func (s *Server) loginRecordFail(ctx context.Context, ip, email string) {
	if s.rdb == nil || s.cfg.LoginMaxFails <= 0 {
		return
	}
	emailKey, ipKey := loginFailKeys(ip, email)
	for _, k := range []string{emailKey, ipKey} {
		if n, err := s.rdb.Incr(ctx, k).Result(); err == nil && n == 1 {
			_ = s.rdb.Expire(ctx, k, s.cfg.LoginLockWindow).Err()
		}
	}
}

func (s *Server) loginRecordSuccess(ctx context.Context, ip, email string) {
	if s.rdb == nil {
		return
	}
	emailKey, ipKey := loginFailKeys(ip, email)
	_ = s.rdb.Del(ctx, emailKey, ipKey).Err()
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var req loginReq
	if !decode(w, r, &req) {
		return
	}
	ip := clientIP(r)
	if blocked, retry := s.loginBlocked(r.Context(), ip, req.Email); blocked {
		w.Header().Set("Retry-After", strconv.Itoa(int(retry.Seconds())))
		writeErr(w, http.StatusTooManyRequests, "登录尝试过多，请稍后再试")
		return
	}
	c, err := s.st.AuthByEmail(r.Context(), req.Email)
	if err != nil {
		s.loginRecordFail(r.Context(), ip, req.Email)
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	ok, err := auth.VerifyPassword(req.Password, c.PasswordHash)
	if err != nil || !ok {
		s.loginRecordFail(r.Context(), ip, req.Email)
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if c.Status != "active" {
		writeErr(w, http.StatusForbidden, "account disabled")
		return
	}
	s.loginRecordSuccess(r.Context(), ip, req.Email)
	s.issueTokens(w, r, c)
}

func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	var req tokenReq
	if !decode(w, r, &req) {
		return
	}
	uid, err := s.st.ConsumeRefresh(r.Context(), auth.HashToken(req.RefreshToken))
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "invalid refresh token")
		return
	}
	c, err := s.st.CredentialByID(r.Context(), uid)
	if err != nil {
		writeErr(w, http.StatusUnauthorized, "invalid refresh token")
		return
	}
	// A disabled/suspended account must not keep renewing tokens for the 30-day
	// refresh window; block here even though the (rotated) token was otherwise valid.
	if c.Status != "active" {
		writeErr(w, http.StatusForbidden, "account disabled")
		return
	}
	s.issueTokens(w, r, c)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	var req tokenReq
	if !decode(w, r, &req) {
		return
	}
	if req.RefreshToken != "" {
		_ = s.st.RevokeRefresh(r.Context(), auth.HashToken(req.RefreshToken))
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	// API-key principals have no user row; answer with a synthetic profile so
	// scripts can use GET /auth/me as a cheap credential check.
	if p.UserID == 0 {
		writeJSON(w, http.StatusOK, userView{ID: p.UserUUID, Name: "API Key", Role: p.Role})
		return
	}
	c, err := s.st.CredentialByID(r.Context(), p.UserID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, http.StatusNotFound, "user not found")
			return
		}
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	writeJSON(w, http.StatusOK, viewOf(c))
}

// updateMe lets the logged-in user change their own display name / login email.
func (s *Server) updateMe(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if p.UserID == 0 {
		writeErr(w, http.StatusBadRequest, "api-key principal has no user profile")
		return
	}
	var req struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := s.st.UpdateUserSelf(r.Context(), p.UserID, req.Name, req.Email); err != nil {
		writeErr(w, http.StatusConflict, "email already in use or update failed")
		return
	}
	c, err := s.st.CredentialByID(r.Context(), p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	writeJSON(w, http.StatusOK, viewOf(c))
}

// changePassword lets the logged-in user change their own password (verifies the old one).
func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if p.UserID == 0 {
		writeErr(w, http.StatusBadRequest, "api-key principal has no user profile")
		return
	}
	var req struct {
		OldPassword string `json:"old_password"`
		NewPassword string `json:"new_password"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := auth.ValidatePasswordPolicy(req.NewPassword); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	c, err := s.st.CredentialByID(r.Context(), p.UserID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	ok, _ := auth.VerifyPassword(req.OldPassword, c.PasswordHash)
	if !ok {
		writeErr(w, http.StatusForbidden, "old password incorrect")
		return
	}
	hash, err := auth.HashPassword(req.NewPassword)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash failed")
		return
	}
	if err := s.st.SetUserPasswordByID(r.Context(), p.UserID, hash); err != nil {
		writeErr(w, http.StatusInternalServerError, "update failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
