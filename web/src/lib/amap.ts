// Build an Amap (高德) URI that navigates to a WGS-84 point. Opens the Amap app
// on mobile (turn-by-turn) or the web map on desktop. coordinate=wgs84 avoids
// the GCJ-02 double-shift since we store/serve raw GPS coordinates.
export function amapNavLink(lat: number, lon: number, name: string): string {
  const q = new URLSearchParams({
    position: `${String(lon)},${String(lat)}`,
    name,
    src: 'ml307c-tracker',
    coordinate: 'wgs84',
    callnative: '1',
  })
  return `https://uri.amap.com/marker?${q.toString()}`
}
