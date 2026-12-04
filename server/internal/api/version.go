package api

import (
	"net/http"

	"github.com/ml307c/locsrv/internal/version"
)

// versionInfo returns the backend semantic version. Public (no auth), like /healthz,
// so the web app can show "Backend: vX.Y.Z" without a session.
func (s *Server) versionInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"version": version.Version})
}
