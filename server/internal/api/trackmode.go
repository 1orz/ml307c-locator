package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/store"
)

const (
	trackFastLoc        = 5  // seconds — high-frequency reporting interval
	trackDefaultMinutes = 10 // default tracking window
	trackMaxMinutes     = 60 // safety cap (battery/quota)
	trackRevertLoc      = 60 // fallback interval when no prior loc is known
)

// applyConfig bumps the desired config's monotonic ts, persists it, logs the push
// for confirmation tracking, and best-effort publishes it to the device.
func (s *Server) applyConfig(ctx context.Context, id int64, sn string, cfg store.DeviceConfig) error {
	prev, _ := s.st.DesiredTS(ctx, id)
	ts := nowUnix()
	if prev >= ts {
		ts = prev + 1
	}
	cfg.TS = ts
	if err := s.st.UpsertDesired(ctx, id, cfg); err != nil {
		return err
	}
	payload := buildConfigPayload(cfg)
	_ = s.st.InsertConfigPush(ctx, id, ts, payload)
	if s.pub != nil {
		if err := s.pub.PublishConfig(sn, payload); err != nil {
			s.log.Warn("track config publish", "sn", sn, "err", err)
		}
	}
	return nil
}

// startTrackMode bumps a device to high-frequency reporting for a bounded window,
// preserving the other config fields, and schedules an automatic revert.
func (s *Server) startTrackMode(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	var req struct {
		Minutes int `json:"minutes"`
	}
	if !decode(w, r, &req) {
		return
	}
	minutes := req.Minutes
	if minutes <= 0 {
		minutes = trackDefaultMinutes
	}
	if minutes > trackMaxMinutes {
		minutes = trackMaxMinutes
	}
	filter := tenantFilter(p)
	uuid := chi.URLParam(r, "id")
	d, err := s.st.GetDevice(r.Context(), filter, uuid)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	id, err := s.st.DeviceIDByUUID(r.Context(), filter, uuid)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	desired := s.st.ReadDesiredByID(r.Context(), id)
	fast := trackFastLoc
	cfg := store.DeviceConfig{Loc: &fast}
	var prevLoc *int
	if desired != nil {
		prevLoc = desired.Loc
		cfg.Status, cfg.Move, cfg.Agnss = desired.Status, desired.Move, desired.Agnss
	}
	if err := s.applyConfig(r.Context(), id, d.SN, cfg); err != nil {
		writeErr(w, http.StatusInternalServerError, "config push failed")
		return
	}
	revertAt := time.Now().Add(time.Duration(minutes) * time.Minute)
	_ = s.st.StartTrackMode(r.Context(), id, prevLoc, revertAt)
	writeJSON(w, http.StatusAccepted, map[string]any{"until": revertAt.Unix(), "loc": fast})
}

// stopTrackMode reverts a device to its pre-tracking interval immediately.
func (s *Server) stopTrackMode(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	if !p.CanWrite() {
		writeErr(w, http.StatusForbidden, "write permission required")
		return
	}
	filter := tenantFilter(p)
	uuid := chi.URLParam(r, "id")
	d, err := s.st.GetDevice(r.Context(), filter, uuid)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	id, err := s.st.DeviceIDByUUID(r.Context(), filter, uuid)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "lookup failed")
		return
	}
	prevLoc, _, _ := s.st.TrackModeOf(r.Context(), id)
	s.revertTrack(r.Context(), id, d.SN, prevLoc)
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// revertTrack restores a device's loc interval to prevLoc (or a default) and ends
// the tracking session, preserving other config fields.
func (s *Server) revertTrack(ctx context.Context, id int64, sn string, prevLoc *int) {
	loc := trackRevertLoc
	if prevLoc != nil && *prevLoc > 0 {
		loc = *prevLoc
	}
	l := loc
	cfg := store.DeviceConfig{Loc: &l}
	if desired := s.st.ReadDesiredByID(ctx, id); desired != nil {
		cfg.Status, cfg.Move, cfg.Agnss = desired.Status, desired.Move, desired.Agnss
	}
	_ = s.applyConfig(ctx, id, sn, cfg)
	_ = s.st.ClearTrackMode(ctx, id)
}

// runTrackReverter periodically reverts expired tracking sessions back to their
// original interval (runs in the api process, which owns the config publisher).
func (s *Server) runTrackReverter(ctx context.Context) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			exp, err := s.st.ExpiredTrackModes(ctx)
			if err != nil {
				s.log.Error("track reverter", "err", err)
				continue
			}
			for _, e := range exp {
				s.revertTrack(ctx, e.DeviceID, e.SN, e.PrevLoc)
			}
		}
	}
}
