package api

import (
	"net/http"

	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/notify"
)

// vapidKey returns the server's VAPID application server key so the browser can
// subscribe. Empty publicKey means Web Push is not configured.
func (s *Server) vapidKey(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"publicKey": notify.VAPIDPublicKey()})
}

type pushSubReq struct {
	Endpoint string `json:"endpoint"`
	Keys     struct {
		P256dh string `json:"p256dh"`
		Auth   string `json:"auth"`
	} `json:"keys"`
}

// subscribePush registers the caller's browser push subscription.
func (s *Server) subscribePush(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if p.UserID == 0 { // push subscriptions are per-user; API-key has no user row
		writeErr(w, http.StatusBadRequest, "browser user session required")
		return
	}
	var req pushSubReq
	if !decode(w, r, &req) {
		return
	}
	if req.Endpoint == "" || req.Keys.P256dh == "" || req.Keys.Auth == "" {
		writeErr(w, http.StatusBadRequest, "endpoint + keys required")
		return
	}
	if err := s.st.UpsertPushSub(r.Context(), p.UserID, p.TenantID, req.Endpoint, req.Keys.P256dh, req.Keys.Auth, r.UserAgent()); err != nil {
		writeErr(w, http.StatusInternalServerError, "subscribe failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// unsubscribePush removes the caller's browser push subscription.
func (s *Server) unsubscribePush(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	var req struct {
		Endpoint string `json:"endpoint"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := s.st.DeletePushSub(r.Context(), p.UserID, req.Endpoint); err != nil {
		writeErr(w, http.StatusInternalServerError, "unsubscribe failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
