package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/ml307c/locsrv/internal/amap"
	"github.com/ml307c/locsrv/internal/auth"
	"github.com/ml307c/locsrv/internal/domain"
	"github.com/ml307c/locsrv/internal/geo"
	"github.com/ml307c/locsrv/internal/store"
)

// maxSnapPoints bounds AMap grasproad usage per request (each 500 = one call).
const maxSnapPoints = 5000

// maxTrackSpan caps any track/export/snap window so a huge from..to range (or a
// burst-reporting device) can't stream an unbounded number of rows into memory and
// OOM the API. 90 days is well beyond any real playback need.
const maxTrackSpan = 90 * 24 * time.Hour

// clampTrackSpan shrinks [from,to] to at most maxTrackSpan, keeping the most recent end.
func clampTrackSpan(from, to time.Time) time.Time {
	if to.Sub(from) > maxTrackSpan {
		return to.Add(-maxTrackSpan)
	}
	return from
}

func (s *Server) positions(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	ps, err := s.st.Positions(r.Context(), tenantFilter(p), deviceScopeUser(p))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	sys := geo.ParseSystem(r.URL.Query().Get("cs"))
	for i := range ps {
		ps[i].Lat, ps[i].Lon = geo.Convert(ps[i].Lat, ps[i].Lon, sys)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": ps})
}

// devicesPage returns a filtered/sorted/paged slice of devices + total, for the
// server-side device grid.
func (s *Server) devicesPage(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	q := r.URL.Query()
	var online *bool
	switch q.Get("online") {
	case "true":
		b := true
		online = &b
	case "false":
		b := false
		online = &b
	}
	limit := parseIntDefault(q.Get("limit"), 25)
	offset := parseIntDefault(q.Get("offset"), 0)
	items, total, err := s.st.ListDevicesPaged(r.Context(), tenantFilter(p), deviceScopeUser(p),
		q.Get("q"), online, q.Get("group"), q.Get("sort"), q.Get("dir"), limit, offset)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

// deviceSummary returns a fleet-health KPI snapshot for the tenant.
func (s *Server) deviceSummary(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	filter := tenantFilter(p)
	st, err := s.st.DeviceSummary(r.Context(), filter, deviceScopeUser(p), s.cfg.LowBatteryPct)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	open, _ := s.st.CountOpenAlerts(r.Context(), filter)
	writeJSON(w, http.StatusOK, map[string]any{
		"total": st.Total, "online": st.Online, "offline": st.Offline,
		"low_battery": st.LowBattery, "armed": st.Armed, "alerts_open": open,
	})
}

// trackExport streams a device trajectory as GPX or CSV (WGS-84). Auth-gated like
// the other reads; the browser fetches it with the bearer token and saves the blob.
func (s *Server) trackExport(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	q := r.URL.Query()
	from := parseTime(q.Get("from"), time.Now().Add(-24*time.Hour))
	to := parseTime(q.Get("to"), time.Now())
	from = clampTrackSpan(from, to)
	pts, err := s.st.Track(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), from, to, "raw")
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	switch q.Get("format") {
	case "gpx":
		w.Header().Set("Content-Type", "application/gpx+xml; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="track.gpx"`)
		writeTrackGPX(w, pts)
	case "kml":
		w.Header().Set("Content-Type", "application/vnd.google-earth.kml+xml; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="track.kml"`)
		writeTrackKML(w, pts)
	default:
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="track.csv"`)
		writeTrackCSV(w, pts)
	}
}

func writeTrackCSV(w http.ResponseWriter, pts []domain.TrackPoint) {
	fmt.Fprintln(w, "ts,datetime,lat,lon,spd_kmh,cog,alt_m,sat,hdop,fix")
	for _, p := range pts {
		fmt.Fprintf(w, "%d,%s,%.6f,%.6f,%.1f,%.0f,%.1f,%d,%.1f,%s\n",
			p.TS, time.Unix(p.TS, 0).UTC().Format(time.RFC3339),
			p.Lat, p.Lon, p.Spd, p.Cog, p.Alt, p.Sat, p.Hdop, p.Fix)
	}
}

func writeTrackGPX(w http.ResponseWriter, pts []domain.TrackPoint) {
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?>`+"\n")
	fmt.Fprint(w, `<gpx version="1.1" creator="ml307c-tracker" xmlns="http://www.topografix.com/GPX/1/1">`+"\n<trk><trkseg>\n")
	for _, p := range pts {
		fmt.Fprintf(w, `<trkpt lat="%.6f" lon="%.6f"><ele>%.1f</ele><time>%s</time></trkpt>`+"\n",
			p.Lat, p.Lon, p.Alt, time.Unix(p.TS, 0).UTC().Format(time.RFC3339))
	}
	fmt.Fprint(w, "</trkseg></trk></gpx>\n")
}

// writeTrackKML emits a Google-Earth-compatible LineString of the track (WGS-84,
// KML coordinate order is lon,lat[,alt]).
func writeTrackKML(w http.ResponseWriter, pts []domain.TrackPoint) {
	fmt.Fprint(w, `<?xml version="1.0" encoding="UTF-8"?>`+"\n")
	fmt.Fprint(w, `<kml xmlns="http://www.opengis.net/kml/2.2"><Document><name>track</name>`+"\n")
	fmt.Fprint(w, `<Placemark><name>track</name><LineString><tessellate>1</tessellate><coordinates>`+"\n")
	for _, p := range pts {
		fmt.Fprintf(w, "%.6f,%.6f,%.1f\n", p.Lon, p.Lat, p.Alt)
	}
	fmt.Fprint(w, "</coordinates></LineString></Placemark></Document></kml>\n")
}

// geoSearch proxies an AMap POI keyword search (server-side signed), returning
// WGS-84 results. Used by the map search box when an AMap basemap is active.
func (s *Server) geoSearch(w http.ResponseWriter, r *http.Request) {
	if s.amap == nil {
		writeErr(w, http.StatusServiceUnavailable, "地点搜索未配置")
		return
	}
	q := r.URL.Query().Get("q")
	if q == "" {
		writeJSON(w, http.StatusOK, map[string]any{"items": []amap.Place{}})
		return
	}
	places, err := s.amap.PlaceSearch(r.Context(), q)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "搜索失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": places})
}

func (s *Server) nearest(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	q := r.URL.Query()
	lat, err1 := strconv.ParseFloat(q.Get("lat"), 64)
	lon, err2 := strconv.ParseFloat(q.Get("lon"), 64)
	if err1 != nil || err2 != nil {
		writeErr(w, http.StatusBadRequest, "lat and lon required")
		return
	}
	radius := parseFloatDefault(q.Get("radius_m"), 5000)
	// Clamp limit to a sane range so a negative value can't blow up the query and a huge
	// value can't force an unbounded scan.
	limit := parseIntDefault(q.Get("limit"), 20)
	if limit < 1 || limit > 500 {
		limit = 20
	}
	res, err := s.st.Nearest(r.Context(), tenantFilter(p), deviceScopeUser(p), lat, lon, radius, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	sys := geo.ParseSystem(q.Get("cs"))
	for i := range res {
		res[i].Lat, res[i].Lon = geo.Convert(res[i].Lat, res[i].Lon, sys)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": res})
}

func (s *Server) track(w http.ResponseWriter, r *http.Request) {
	p, _ := auth.FromContext(r.Context())
	q := r.URL.Query()
	from := parseTime(q.Get("from"), time.Now().Add(-24*time.Hour))
	to := parseTime(q.Get("to"), time.Now())
	from = clampTrackSpan(from, to)
	agg := chooseAgg(q.Get("downsample"), to.Sub(from))

	pts, err := s.st.Track(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), from, to, agg)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	// Accept `cs` (what the web client and the other endpoints send); keep `to_sys` as a
	// fallback for older callers. Previously only `to_sys` was read, so the client's `cs`
	// was silently ignored.
	csParam := q.Get("cs")
	if csParam == "" {
		csParam = q.Get("to_sys")
	}
	sys := geo.ParseSystem(csParam)
	for i := range pts {
		pts[i].Lat, pts[i].Lon = geo.Convert(pts[i].Lat, pts[i].Lon, sys)
	}
	writeJSON(w, http.StatusOK, map[string]any{"downsample": agg, "points": pts})
}

// trackSnapped returns the device's track corrected onto the road network via
// AMap grasproad (高德 轨迹纠偏), as WGS-84 [lon,lat] points for playback.
func (s *Server) trackSnapped(w http.ResponseWriter, r *http.Request) {
	if s.amap == nil {
		writeErr(w, http.StatusServiceUnavailable, "道路纠偏未配置")
		return
	}
	p, _ := auth.FromContext(r.Context())
	q := r.URL.Query()
	from := parseTime(q.Get("from"), time.Now().Add(-24*time.Hour))
	to := parseTime(q.Get("to"), time.Now())
	from = clampTrackSpan(from, to)

	pts, err := s.st.Track(r.Context(), tenantFilter(p), chi.URLParam(r, "id"), from, to, "raw")
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "query failed")
		return
	}
	if len(pts) < 2 {
		writeJSON(w, http.StatusOK, map[string]any{"points": [][2]float64{}})
		return
	}
	if len(pts) > maxSnapPoints {
		pts = pts[len(pts)-maxSnapPoints:] // keep the most recent window
	}
	in := make([]amap.TrackPt, len(pts))
	for i, tp := range pts {
		in[i] = amap.TrackPt{Lat: tp.Lat, Lon: tp.Lon, Spd: tp.Spd, Cog: tp.Cog, TS: tp.TS}
	}
	snapped, err := s.amap.SnapRoad(r.Context(), in)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "纠偏失败："+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"points": snapped})
}

// chooseAgg picks the source view: explicit override, else by time span.
func chooseAgg(override string, span time.Duration) string {
	switch override {
	case "raw":
		return "raw"
	case "1m":
		return "1m"
	}
	if span > 7*24*time.Hour {
		return "1m"
	}
	return "raw"
}

func parseTime(s string, def time.Time) time.Time {
	if s == "" {
		return def
	}
	if sec, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Unix(sec, 0).UTC()
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return def
}

// parseTimePtr parses a unix-seconds or RFC3339 timestamp, returning nil for an
// empty/invalid value (an unbounded filter bound).
func parseTimePtr(s string) *time.Time {
	if s == "" {
		return nil
	}
	if sec, err := strconv.ParseInt(s, 10, 64); err == nil {
		t := time.Unix(sec, 0).UTC()
		return &t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return &t
	}
	return nil
}

func parseFloatDefault(s string, def float64) float64 {
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		return v
	}
	return def
}

func parseIntDefault(s string, def int) int {
	if v, err := strconv.Atoi(s); err == nil {
		return v
	}
	return def
}
