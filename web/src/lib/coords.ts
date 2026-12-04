// Client-side WGS-84 -> GCJ-02 conversion. We always store/serve WGS-84; when the
// active basemap is GCJ-02 (Amap), points must be shifted or they land ~hundreds of
// metres off. WGS-84 basemaps (OSM / Tianditu / Google-intl) need no conversion.

export type CoordSystem = 'wgs84' | 'gcj02'

const A = 6378245.0
const EE = 0.00669342162296594

function outOfChina(lat: number, lon: number): boolean {
  return lon < 72.004 || lon > 137.8347 || lat < 0.8293 || lat > 55.8271
}

function transformLat(x: number, y: number): number {
  let ret = -100.0 + 2.0 * x + 3.0 * y + 0.2 * y * y + 0.1 * x * y + 0.2 * Math.sqrt(Math.abs(x))
  ret += ((20.0 * Math.sin(6.0 * x * Math.PI) + 20.0 * Math.sin(2.0 * x * Math.PI)) * 2.0) / 3.0
  ret += ((20.0 * Math.sin(y * Math.PI) + 40.0 * Math.sin((y / 3.0) * Math.PI)) * 2.0) / 3.0
  ret += ((160.0 * Math.sin((y / 12.0) * Math.PI) + 320 * Math.sin((y * Math.PI) / 30.0)) * 2.0) / 3.0
  return ret
}

function transformLon(x: number, y: number): number {
  let ret = 300.0 + x + 2.0 * y + 0.1 * x * x + 0.1 * x * y + 0.1 * Math.sqrt(Math.abs(x))
  ret += ((20.0 * Math.sin(6.0 * x * Math.PI) + 20.0 * Math.sin(2.0 * x * Math.PI)) * 2.0) / 3.0
  ret += ((20.0 * Math.sin(x * Math.PI) + 40.0 * Math.sin((x / 3.0) * Math.PI)) * 2.0) / 3.0
  ret += ((150.0 * Math.sin((x / 12.0) * Math.PI) + 300.0 * Math.sin((x / 30.0) * Math.PI)) * 2.0) / 3.0
  return ret
}

function wgs84ToGcj02(lat: number, lon: number): [number, number] {
  if (outOfChina(lat, lon)) return [lat, lon]
  let dLat = transformLat(lon - 105.0, lat - 35.0)
  let dLon = transformLon(lon - 105.0, lat - 35.0)
  const radLat = (lat / 180.0) * Math.PI
  let magic = Math.sin(radLat)
  magic = 1 - EE * magic * magic
  const sqrtMagic = Math.sqrt(magic)
  dLat = (dLat * 180.0) / (((A * (1 - EE)) / (magic * sqrtMagic)) * Math.PI)
  dLon = (dLon * 180.0) / ((A / sqrtMagic) * Math.cos(radLat) * Math.PI)
  return [lat + dLat, lon + dLon]
}

// toLngLat returns a MapLibre-ready [lon, lat] in the basemap's coordinate system.
export function toLngLat(lat: number, lon: number, system: CoordSystem): [number, number] {
  if (system === 'gcj02') {
    const [glat, glon] = wgs84ToGcj02(lat, lon)
    return [glon, glat]
  }
  return [lon, lat]
}

// Inverse: GCJ-02 -> WGS-84 by iterative refinement (no closed form exists).
function gcj02ToWgs84(glat: number, glon: number): [number, number] {
  if (outOfChina(glat, glon)) return [glat, glon]
  let wlat = glat
  let wlon = glon
  for (let i = 0; i < 12; i++) {
    const [tlat, tlon] = wgs84ToGcj02(wlat, wlon)
    const dlat = tlat - glat
    const dlon = tlon - glon
    wlat -= dlat
    wlon -= dlon
    if (Math.abs(dlat) < 1e-9 && Math.abs(dlon) < 1e-9) break
  }
  return [wlat, wlon]
}

// fromLngLat converts a map-clicked [lon, lat] (in the basemap's system) back to
// WGS-84 [lon, lat] for storage. Inverse of toLngLat.
export function fromLngLat(lon: number, lat: number, system: CoordSystem): [number, number] {
  if (system === 'gcj02') {
    const [wlat, wlon] = gcj02ToWgs84(lat, lon)
    return [wlon, wlat]
  }
  return [lon, lat]
}
