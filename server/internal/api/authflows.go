package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/notify"
	"github.com/ml307c/locsrv/internal/store"
)

var validInviteRole = map[string]bool{"admin": true, "operator": true, "viewer": true}

// forgotPassword issues a reset link by email. It always returns 200 (never reveals
// whether the account exists) and sends the email out-of-band when SMTP is configured.
func (s *Server) forgotPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Email string `json:"email"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Email == "" {
		writeErr(w, http.StatusBadRequest, "email required")
		return
	}
	token, hash, err := auth.NewRefreshToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token failed")
		return
	}
	name, ok, _ := s.st.CreatePasswordReset(r.Context(), req.Email, hash, time.Now().Add(time.Hour))
	if ok && notify.SMTPEnabled() && s.cfg.AppBaseURL != "" {
		link := s.cfg.AppBaseURL + "/reset?token=" + token
		body := fmt.Sprintf("你好 %s，\n\n点击以下链接重置密码（1 小时内有效）：\n%s\n\n若非本人操作，请忽略此邮件。", name, link)
		go func() { _ = notify.SendMail([]string{req.Email}, "重置密码 · ML307C 定位平台", body) }()
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// resetPassword sets a new password from a valid reset token and revokes sessions.
func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	// Enforce the SAME complexity policy as change-password (not just a length check),
	// so the reset flow can't be used to set a weak password.
	if auth.ValidatePasswordPolicy(req.Password) != nil {
		writeErr(w, http.StatusBadRequest, "密码需 8–32 位，且包含大小写字母、数字与符号")
		return
	}
	uid, err := s.st.ConsumePasswordReset(r.Context(), auth.HashToken(req.Token))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusBadRequest, "链接无效或已过期")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "reset failed")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash failed")
		return
	}
	if err := s.st.SetUserPasswordByID(r.Context(), uid, hash); err != nil {
		writeErr(w, http.StatusInternalServerError, "update failed")
		return
	}
	_ = s.st.RevokeAllRefreshByUser(r.Context(), uid)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// inviteUser creates a pending invitation (admin/superadmin) and returns the link.
func (s *Server) inviteUser(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var req struct {
		Email    string `json:"email"`
		Name     string `json:"name"`
		Role     string `json:"role"`
		TenantID string `json:"tenant_id"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Email == "" || !validInviteRole[req.Role] {
		writeErr(w, http.StatusBadRequest, "email and a valid role (admin/operator/viewer) required")
		return
	}
	tenantID, ok := s.resolveTenant(w, r, p, req.TenantID)
	if !ok {
		return
	}
	if over, limit, qerr := s.st.QuotaExceeded(r.Context(), tenantID, "users"); qerr == nil && over {
		writeErr(w, http.StatusForbidden, fmt.Sprintf("用户数量已达套餐上限（%d 个）", limit))
		return
	}
	token, hash, err := auth.NewRefreshToken()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "token failed")
		return
	}
	if err := s.st.CreateInvite(r.Context(), &tenantID, req.Email, req.Name, req.Role, hash, p.UserID, time.Now().Add(72*time.Hour)); err != nil {
		writeErr(w, http.StatusInternalServerError, "invite failed")
		return
	}
	link := ""
	if s.cfg.AppBaseURL != "" {
		link = s.cfg.AppBaseURL + "/invite?token=" + token
	}
	if link != "" && notify.SMTPEnabled() {
		body := fmt.Sprintf("你被邀请加入 ML307C 定位平台。\n\n点击以下链接设置密码并激活账号（72 小时内有效）：\n%s", link)
		go func() { _ = notify.SendMail([]string{req.Email}, "账号邀请 · ML307C 定位平台", body) }()
	}
	// Return the link so an admin can share it manually when email isn't configured.
	writeJSON(w, http.StatusCreated, map[string]string{"link": link})
}

// getInvite returns a pending invite's public detail (accept page).
func (s *Server) getInvite(w http.ResponseWriter, r *http.Request) {
	info, err := s.st.GetInvite(r.Context(), auth.HashToken(chi.URLParam(r, "token")))
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "邀请无效或已过期")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	writeJSON(w, http.StatusOK, info)
}

// acceptInvite creates the invited user with their chosen name + password.
func (s *Server) acceptInvite(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name     string `json:"name"`
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	// Same complexity policy as change-password / reset.
	if auth.ValidatePasswordPolicy(req.Password) != nil {
		writeErr(w, http.StatusBadRequest, "密码需 8–32 位，且包含大小写字母、数字与符号")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "hash failed")
		return
	}
	u, err := s.st.AcceptInvite(r.Context(), auth.HashToken(chi.URLParam(r, "token")), req.Name, hash)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusBadRequest, "邀请无效或已过期")
		return
	}
	if err != nil {
		writeErr(w, http.StatusConflict, "该邮箱可能已注册")
		return
	}
	writeJSON(w, http.StatusCreated, u)
}
