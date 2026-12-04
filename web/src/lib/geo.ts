// Shared geometry helpers for rendering geofences/drafts on any map engine.
// All inputs/outputs are WGS-84 [lon,lat]; the caller converts to the basemap system.

// circleRing builds a WGS-84 ring approximating a circle (metres → degrees).
export function circleRing(center: [number, number], radiusM: number): [number, number][] {
  const [lon, lat] = center
  const dLat = radiusM / 111320
  const dLon = radiusM / (111320 * Math.cos((lat * Math.PI) / 180))
  const ring: [number, number][] = []
  for (let i = 0; i <= 64; i++) {
    const t = (2 * Math.PI * i) / 64
    ring.push([lon + dLon * Math.cos(t), lat + dLat * Math.sin(t)])
  }
  return ring
}

export function shapeRingWgs84(s: {
  kind: string
  center?: [number, number]
  radius_m?: number
  polygon?: [number, number][]
}): [number, number][] | null {
  if (s.kind === 'circle' && s.center && s.radius_m) return circleRing(s.center, s.radius_m)
  if (s.kind === 'polygon' && s.polygon && s.polygon.length >= 3) {
    const ring = [...s.polygon]
    const a = ring[0]
    const b = ring[ring.length - 1]
    if (a && b && (a[0] !== b[0] || a[1] !== b[1])) ring.push(a)
    return ring
  }
  return null
}
