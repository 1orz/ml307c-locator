package api

import (
	"net/http"
	"strconv"

	"github.com/ml307c/locsrv/internal/auth"
)

// listAudit returns recent audit entries within tenant scope (admin+; superadmin all).
func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	limit := 200
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 {
		limit = v
	}
	logs, err := s.st.ListAudit(r.Context(), tenantFilter(p), limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "list failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": logs})
}
