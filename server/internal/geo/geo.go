// Package geo converts between WGS-84 (stored), GCJ-02 (Amap/Tencent) and BD-09 (Baidu).
// The database always stores WGS-84; conversion happens at the API edge per ?to= param.
package geo

import "math"

const (
	a  = 6378245.0           // krasovsky 1940 semi-major axis
	ee = 0.00669342162296594 // eccentricity squared
)

// System identifies a coordinate reference frame.
type System string

const (
	WGS84 System = "wgs84"
	GCJ02 System = "gcj02"
	BD09  System = "bd09"
)

// outOfChina returns true for points outside mainland China, where no offset applies.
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

// WGS84ToGCJ02 applies the GCJ-02 offset.
func WGS84ToGCJ02(lat, lon float64) (float64, float64) {
	if outOfChina(lat, lon) {
		return lat, lon
	}
	dLat := transformLat(lon-105.0, lat-35.0)
	dLon := transformLon(lon-105.0, lat-35.0)
	radLat := lat / 180.0 * math.Pi
	magic := math.Sin(radLat)
	magic = 1 - ee*magic*magic
	sqrtMagic := math.Sqrt(magic)
	dLat = (dLat * 180.0) / ((a * (1 - ee)) / (magic * sqrtMagic) * math.Pi)
	dLon = (dLon * 180.0) / (a / sqrtMagic * math.Cos(radLat) * math.Pi)
	return lat + dLat, lon + dLon
}

// GCJ02ToBD09 applies the Baidu offset on top of GCJ-02.
func GCJ02ToBD09(lat, lon float64) (float64, float64) {
	const xPi = math.Pi * 3000.0 / 180.0
	z := math.Sqrt(lon*lon+lat*lat) + 0.00002*math.Sin(lat*xPi)
	theta := math.Atan2(lat, lon) + 0.000003*math.Cos(lon*xPi)
	return z*math.Sin(theta) + 0.006, z*math.Cos(theta) + 0.0065
}

// Convert transforms a WGS-84 point into the requested system.
func Convert(lat, lon float64, to System) (float64, float64) {
	switch to {
	case GCJ02:
		return WGS84ToGCJ02(lat, lon)
	case BD09:
		glat, glon := WGS84ToGCJ02(lat, lon)
		return GCJ02ToBD09(glat, glon)
	default:
		return lat, lon
	}
}

// ParseSystem normalises a query-string value, defaulting to WGS-84.
func ParseSystem(s string) System {
	switch System(s) {
	case GCJ02:
		return GCJ02
	case BD09:
		return BD09
	default:
		return WGS84
	}
}
