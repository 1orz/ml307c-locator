// Package amap is a minimal client for AMap (高德) IoT positioning — resolving
// an approximate coordinate from cell towers and/or WiFi scans (基站/WiFi 定位).
// Requests are signed with the Web服务 key + private key; results are converted
// from GCJ-02 to WGS-84 (the coordinate system the rest of the platform uses).
package amap

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Client performs signed AMap IoT positioning lookups.
type Client struct {
	key    string
	priv   string
	hc     *http.Client
	revMu  sync.Mutex
	revCsh map[string]string // grid-rounded coord -> formatted address (bounded)
}

// New returns a client, or nil when credentials are not configured (LBS disabled).
func New(key, priv string) *Client {
	if key == "" || priv == "" {
		return nil
	}
	return &Client{key: key, priv: priv, hc: &http.Client{Timeout: 6 * time.Second}, revCsh: map[string]string{}}
}

const revCacheMax = 5000

// ReverseGeocode resolves a WGS-84 coordinate to a human-readable address via AMap
// regeo. Results are cached on a ~11m grid to bound quota (regeo is billed per call).
func (c *Client) ReverseGeocode(ctx context.Context, lat, lon float64) (string, error) {
	key := fmt.Sprintf("%.4f,%.4f", lat, lon)
	c.revMu.Lock()
	if v, ok := c.revCsh[key]; ok {
		c.revMu.Unlock()
		return v, nil
	}
	c.revMu.Unlock()

	glat, glon := wgs84ToGCJ02(lat, lon)
	params := url.Values{}
	params.Set("key", c.key)
	params.Set("location", fmt.Sprintf("%.6f,%.6f", glon, glat)) // lon,lat (GCJ-02)
	params.Set("output", "json")
	params.Set("extensions", "base")
	params.Set("sig", sign(params, c.priv))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://restapi.amap.com/v3/geocode/regeo?"+params.Encode(), nil)
	if err != nil {
		return "", err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	var r struct {
		Status    string `json:"status"`
		Info      string `json:"info"`
		Regeocode struct {
			FormattedAddress amapStr `json:"formatted_address"`
		} `json:"regeocode"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return "", err
	}
	if r.Status != "1" {
		return "", fmt.Errorf("amap regeo: %s", r.Info)
	}
	addr := string(r.Regeocode.FormattedAddress)

	c.revMu.Lock()
	if len(c.revCsh) >= revCacheMax {
		c.revCsh = map[string]string{} // simple bounded reset
	}
	c.revCsh[key] = addr
	c.revMu.Unlock()
	return addr, nil
}

// Cell is one base station: signal is dBm (negative, e.g. -90).
type Cell struct {
	MCC, MNC, LAC, CID, Signal int
}

// AP is one WiFi access point.
type AP struct {
	MAC    string
	Signal int
}

// Result is a resolved position in WGS-84 with an accuracy radius in metres.
type Result struct {
	Lat    float64
	Lon    float64
	Radius int
}

// Locate resolves a position from a serving cell, neighbour cells, and/or WiFi APs.
func (c *Client) Locate(ctx context.Context, imei string, main *Cell, near []Cell, aps []AP) (*Result, error) {
	if main == nil && len(aps) == 0 {
		return nil, fmt.Errorf("no cell or wifi data")
	}
	params := url.Values{}
	params.Set("key", c.key)
	params.Set("output", "json")
	if imei == "" {
		imei = "000000000000000"
	}
	params.Set("imei", imei)
	params.Set("cdma", "0")
	if main == nil {
		params.Set("accesstype", "1") // wifi only
	} else {
		params.Set("accesstype", "0") // mobile network
	}
	if main != nil {
		params.Set("bts", btsStr(*main))
		if len(near) > 0 {
			parts := make([]string, 0, len(near))
			for _, n := range near {
				parts = append(parts, btsStr(n))
			}
			params.Set("nearbts", strings.Join(parts, "|"))
		}
	}
	if len(aps) > 0 {
		macs := make([]string, 0, len(aps))
		for _, a := range aps {
			macs = append(macs, formatMAC(a.MAC))
		}
		params.Set("macs", strings.Join(macs, "|"))
	}
	params.Set("sig", sign(params, c.priv))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://apilocate.amap.com/position?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var r struct {
		Status string `json:"status"`
		Info   string `json:"info"`
		Result struct {
			Location string `json:"location"`
			Radius   string `json:"radius"`
			Type     string `json:"type"`
		} `json:"result"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	if r.Status != "1" || r.Result.Location == "" || r.Result.Type == "0" {
		return nil, fmt.Errorf("amap locate: %s", r.Info)
	}
	lonS, latS, ok := strings.Cut(r.Result.Location, ",")
	if !ok {
		return nil, fmt.Errorf("amap bad location %q", r.Result.Location)
	}
	glon, err1 := strconv.ParseFloat(lonS, 64)
	glat, err2 := strconv.ParseFloat(latS, 64)
	if err1 != nil || err2 != nil {
		return nil, fmt.Errorf("amap parse location %q", r.Result.Location)
	}
	wlat, wlon := gcj02ToWGS84(glat, glon)
	radius, _ := strconv.Atoi(r.Result.Radius)
	return &Result{Lat: wlat, Lon: wlon, Radius: radius}, nil
}

// Place is one POI search result, converted to WGS-84.
type Place struct {
	Name    string  `json:"name"`
	Address string  `json:"address"`
	Lat     float64 `json:"lat"`
	Lon     float64 `json:"lon"`
}

// PlaceSearch runs an AMap POI keyword search (高德地点搜索), returning WGS-84 results.
func (c *Client) PlaceSearch(ctx context.Context, keyword string) ([]Place, error) {
	if keyword == "" {
		return nil, nil
	}
	params := url.Values{}
	params.Set("key", c.key)
	params.Set("keywords", keyword)
	params.Set("offset", "10")
	params.Set("output", "json")
	params.Set("page", "1")
	params.Set("sig", sign(params, c.priv))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://restapi.amap.com/v3/place/text?"+params.Encode(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var r struct {
		Status string `json:"status"`
		Info   string `json:"info"`
		Pois   []struct {
			Name     amapStr `json:"name"`
			Address  amapStr `json:"address"`
			Location amapStr `json:"location"`
			Cityname amapStr `json:"cityname"`
			Adname   amapStr `json:"adname"`
		} `json:"pois"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	if r.Status != "1" {
		return nil, fmt.Errorf("amap place: %s", r.Info)
	}
	out := make([]Place, 0, len(r.Pois))
	for _, poi := range r.Pois {
		lonS, latS, ok := strings.Cut(string(poi.Location), ",")
		if !ok {
			continue
		}
		glon, e1 := strconv.ParseFloat(lonS, 64)
		glat, e2 := strconv.ParseFloat(latS, 64)
		if e1 != nil || e2 != nil {
			continue
		}
		wlat, wlon := gcj02ToWGS84(glat, glon)
		out = append(out, Place{
			Name:    string(poi.Name),
			Address: string(poi.Cityname) + string(poi.Adname) + string(poi.Address),
			Lat:     wlat,
			Lon:     wlon,
		})
	}
	return out, nil
}

// amapStr decodes a JSON value that AMap sends as a string, or as [] when empty.
type amapStr string

func (a *amapStr) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || b[0] != '"' {
		return nil // [] / null / non-string → empty
	}
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	*a = amapStr(s)
	return nil
}

// TrackPt is one raw GPS sample (WGS-84) fed into road snapping.
type TrackPt struct {
	Lat, Lon, Spd, Cog float64
	TS                 int64
}

const snapBatchSize = 500 // AMap grasproad accepts up to 500 points per request

// SnapRoad corrects a GPS track onto the road network (高德 轨迹纠偏/抓路) and
// returns the corrected polyline as WGS-84 [lon,lat] points. Input is batched.
func (c *Client) SnapRoad(ctx context.Context, pts []TrackPt) ([][2]float64, error) {
	var out [][2]float64
	for start := 0; start < len(pts); start += snapBatchSize {
		end := min(start+snapBatchSize, len(pts))
		seg, err := c.snapBatch(ctx, pts[start:end])
		if err != nil {
			return nil, err
		}
		out = append(out, seg...)
	}
	return out, nil
}

func (c *Client) snapBatch(ctx context.Context, batch []TrackPt) ([][2]float64, error) {
	if len(batch) == 0 {
		return nil, nil
	}
	type jp struct {
		X  float64 `json:"x"`
		Y  float64 `json:"y"`
		Sp float64 `json:"sp"`
		Ag float64 `json:"ag"`
		Tm int64   `json:"tm"`
	}
	arr := make([]jp, len(batch))
	t0 := batch[0].TS
	for i, p := range batch {
		glat, glon := wgs84ToGCJ02(p.Lat, p.Lon)
		tm := p.TS - t0 // doc: first point is absolute unix, rest are deltas
		if i == 0 {
			tm = p.TS
		}
		arr[i] = jp{X: round6(glon), Y: round6(glat), Sp: p.Spd, Ag: p.Cog, Tm: tm}
	}
	body, err := json.Marshal(arr)
	if err != nil {
		return nil, err
	}
	params := url.Values{}
	params.Set("key", c.key)
	params.Set("sig", sign(params, c.priv)) // grasproad signs the query params only

	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://restapi.amap.com/v4/grasproad/driving?"+params.Encode(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	var r struct {
		Errcode int `json:"errcode"`
		Data    struct {
			Points []struct {
				X float64 `json:"x"`
				Y float64 `json:"y"`
			} `json:"points"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		return nil, err
	}
	if r.Errcode != 0 || len(r.Data.Points) == 0 {
		return nil, fmt.Errorf("grasproad errcode %d", r.Errcode)
	}
	out := make([][2]float64, len(r.Data.Points))
	for i, p := range r.Data.Points {
		wlat, wlon := gcj02ToWGS84(p.Y, p.X)
		out[i] = [2]float64{wlon, wlat}
	}
	return out, nil
}

func round6(v float64) float64 {
	return math.Round(v*1e6) / 1e6
}

func btsStr(c Cell) string {
	return fmt.Sprintf("%d,%d,%d,%d,%d", c.MCC, c.MNC, c.LAC, c.CID, c.Signal)
}

// formatMAC normalises "AABBCC112233" / "aa-bb-.." to "AA:BB:CC:11:22:33".
func formatMAC(m string) string {
	m = strings.ToUpper(m)
	m = strings.NewReplacer(":", "", "-", "", ".", "").Replace(m)
	if len(m) != 12 {
		return m
	}
	var b strings.Builder
	for i := 0; i < 12; i += 2 {
		if i > 0 {
			b.WriteByte(':')
		}
		b.WriteString(m[i : i+2])
	}
	return b.String()
}

// sign computes the AMap digital signature: params sorted by name, joined as
// k=v&..., the private key appended directly, then MD5. Computed on raw values;
// the request transmits URL-encoded values (AMap decodes before verifying).
func sign(params url.Values, priv string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(params.Get(k))
	}
	b.WriteString(priv)
	sum := md5.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// --- GCJ-02 -> WGS-84 (iterative inverse; mirrors the frontend coords.ts) ---

const (
	gcjA  = 6378245.0
	gcjEE = 0.00669342162296594
)

func outOfChina(lat, lon float64) bool {
	return lon < 72.004 || lon > 137.8347 || lat < 0.8293 || lat > 55.8271
}

func transformLat(x, y float64) float64 {
	ret := -100.0 + 2.0*x + 3.0*y + 0.2*y*y + 0.1*x*y + 0.2*math.Sqrt(math.Abs(x))
	ret += (20.0*math.Sin(6.0*x*math.Pi) + 20.0*math.Sin(2.0*x*math.Pi)) * 2.0 / 3.0
	ret += (20.0*math.Sin(y*math.Pi) + 40.0*math.Sin(y/3.0*math.Pi)) * 2.0 / 3.0
	ret += (160.0*math.Sin(y/12.0*math.Pi) + 320*math.Sin(y*math.Pi/30.0)) * 2.0 / 3.0
	return ret
}

func transformLon(x, y float64) float64 {
	ret := 300.0 + x + 2.0*y + 0.1*x*x + 0.1*x*y + 0.1*math.Sqrt(math.Abs(x))
	ret += (20.0*math.Sin(6.0*x*math.Pi) + 20.0*math.Sin(2.0*x*math.Pi)) * 2.0 / 3.0
	ret += (20.0*math.Sin(x*math.Pi) + 40.0*math.Sin(x/3.0*math.Pi)) * 2.0 / 3.0
	ret += (150.0*math.Sin(x/12.0*math.Pi) + 300.0*math.Sin(x/30.0*math.Pi)) * 2.0 / 3.0
	return ret
}

func wgs84ToGCJ02(lat, lon float64) (float64, float64) {
	if outOfChina(lat, lon) {
		return lat, lon
	}
	dLat := transformLat(lon-105.0, lat-35.0)
	dLon := transformLon(lon-105.0, lat-35.0)
	radLat := lat / 180.0 * math.Pi
	magic := math.Sin(radLat)
	magic = 1 - gcjEE*magic*magic
	sqrtMagic := math.Sqrt(magic)
	dLat = dLat * 180.0 / (gcjA * (1 - gcjEE) / (magic * sqrtMagic) * math.Pi)
	dLon = dLon * 180.0 / (gcjA / sqrtMagic * math.Cos(radLat) * math.Pi)
	return lat + dLat, lon + dLon
}

func gcj02ToWGS84(glat, glon float64) (float64, float64) {
	if outOfChina(glat, glon) {
		return glat, glon
	}
	wlat, wlon := glat, glon
	for i := 0; i < 12; i++ {
		tlat, tlon := wgs84ToGCJ02(wlat, wlon)
		dlat := tlat - glat
		dlon := tlon - glon
		wlat -= dlat
		wlon -= dlon
		if math.Abs(dlat) < 1e-9 && math.Abs(dlon) < 1e-9 {
			break
		}
	}
	return wlat, wlon
}
