// Package lbs turns a device's reported cell/WiFi scan (device_locinfo payload)
// into a coordinate via AMap IoT positioning, and persists it as a location fix.
// Shared by ingest (automatic fallback) and the API (manual "基站定位" button).
package lbs

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/ml307c/locsrv/internal/amap"
	"github.com/ml307c/locsrv/internal/store"
)

// flexInt unmarshals a JSON value that may be a number or a string ("460").
type flexInt int

func (f *flexInt) UnmarshalJSON(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	s := string(b)
	if s == "null" {
		return nil
	}
	if s[0] == '"' {
		var str string
		if err := json.Unmarshal(b, &str); err != nil {
			return err
		}
		if str == "" {
			return nil
		}
		n, err := strconv.Atoi(str)
		if err != nil {
			return err
		}
		*f = flexInt(n)
		return nil
	}
	var n int
	if err := json.Unmarshal(b, &n); err != nil {
		return err
	}
	*f = flexInt(n)
	return nil
}

type payload struct {
	Src   string   `json:"src"`
	TS    int64    `json:"ts"`
	GFix  string   `json:"gfix"`
	Cells []cell   `json:"cells"`
	APs   []wifiAP `json:"aps"`
}

type cell struct {
	MCC  flexInt `json:"mcc"`
	MNC  flexInt `json:"mnc"`
	TAC  flexInt `json:"tac"`
	CID  flexInt `json:"cid"`
	PCI  flexInt `json:"pci"`
	RSRP flexInt `json:"rsrp"`
	RSSI flexInt `json:"rssi"`
	Pri  bool    `json:"pri"`
}

type wifiAP struct {
	MAC  string  `json:"mac"`
	RSSI flexInt `json:"rssi"`
}

// HasFix reports whether the payload already carries a GNSS fix (so LBS is unneeded).
func HasFix(raw []byte) bool {
	var p payload
	if json.Unmarshal(raw, &p) != nil {
		return false
	}
	return p.GFix != "" && p.GFix != "none"
}

// Resolve calls AMap with the scan in raw, records the outcome in lbs_lookups
// (success or failure, tagged by src), and returns the result for display.
//
// It deliberately does NOT write the GPS track table (locations): 基站/WiFi fixes
// live only in lbs_lookups so the GNSS trajectory stays pure and the three sources
// (GPS / cell / WiFi) never overwrite each other. It updates the device's
// denormalised last position (last_fix_geom, type "lbs") ONLY when updatePrimary is
// true — the automatic no-GNSS fallback path — so a device that has no GPS fix still
// shows a point on the fleet map, while a manual 基站/WiFi locate never bumps the
// primary GPS marker.
func Resolve(ctx context.Context, cl *amap.Client, st *store.Store, ref store.DeviceRef, imei, src string, updatePrimary bool, raw []byte) (*amap.Result, error) {
	var p payload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}

	var main *amap.Cell
	var near []amap.Cell
	for _, c := range p.Cells {
		ac := amap.Cell{MCC: int(c.MCC), MNC: int(c.MNC), LAC: int(c.TAC), CID: int(c.CID), Signal: signal(c)}
		if main == nil && c.Pri {
			cc := ac
			main = &cc
			continue
		}
		near = append(near, ac)
	}
	if main == nil && len(near) > 0 {
		main = &near[0]
		near = near[1:]
	}

	var aps []amap.AP
	for _, a := range p.APs {
		if a.MAC == "" {
			continue
		}
		aps = append(aps, amap.AP{MAC: a.MAC, Signal: int(a.RSSI)})
	}

	ts := time.Now().UTC()
	if p.TS > 0 {
		ts = time.Unix(p.TS, 0).UTC()
	}

	res, err := cl.Locate(ctx, imei, main, near, aps)
	if err != nil {
		// Record the failed attempt so it surfaces in history + WiFi progress.
		_ = st.InsertLbsLookup(ctx, ref.ID, src, false, nil, nil, nil, &ts, err.Error())
		return nil, err
	}

	scanAt := ts
	_ = st.InsertLbsLookup(ctx, ref.ID, src, true, &res.Lat, &res.Lon, &res.Radius, &scanAt, "")
	if updatePrimary {
		if uerr := st.UpdateLastFix(ctx, ref.ID, ts, res.Lat, res.Lon, "lbs"); uerr != nil {
			return res, uerr
		}
	}
	return res, nil
}

// signal prefers RSSI (dBm), falling back to RSRP, defaulting to a weak value.
func signal(c cell) int {
	if c.RSSI != 0 {
		return int(c.RSSI)
	}
	if c.RSRP != 0 {
		return int(c.RSRP)
	}
	return -95
}
