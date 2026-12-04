package api

import (
	"encoding/json"
	"net/http"

	"github.com/ml307c/locsrv/internal/apperr"
)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// writeAppErr renders an application error under the unified envelope
// {"error": {code,name,category,message,detail,retriable}} with its HTTP status.
func writeAppErr(w http.ResponseWriter, e *apperr.E) {
	writeJSON(w, e.HTTP, map[string]any{"error": e})
}

// writeErr is the legacy helper: it wraps (status, msg) into the same envelope so
// every handler emits a consistent error shape without a per-handler rewrite.
func writeErr(w http.ResponseWriter, status int, msg string) {
	writeAppErr(w, apperr.FromHTTP(status, msg))
}

// maxBodyBytes caps every JSON request body (incl. unauthenticated endpoints like
// login/reset) so a client can't exhaust API memory with a giant payload. 1 MiB is far
// beyond any legitimate body (config, notify config, batch id lists).
const maxBodyBytes = 1 << 20

// decode reads a JSON body into v, returning false (and writing BAD_JSON) on error.
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeAppErr(w, apperr.BadJSON.WithDetail("%v", err))
		return false
	}
	return true
}
