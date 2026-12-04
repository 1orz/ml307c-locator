import { api } from '../api/client'
import type { CoordSystem } from './coords'

export interface GeoResult {
  name: string
  lat: number
  lon: number
}

async function nominatim(q: string): Promise<GeoResult[]> {
  const url = `https://nominatim.openstreetmap.org/search?format=jsonv2&limit=6&q=${encodeURIComponent(q)}`
  const res = await fetch(url, { headers: { 'Accept-Language': 'zh-CN' } })
  if (!res.ok) return []
  const data = (await res.json()) as { display_name: string; lat: string; lon: string }[]
  return data.map((d) => ({ name: d.display_name, lat: Number(d.lat), lon: Number(d.lon) }))
}

// searchPlaces routes to the provider matching the active basemap: AMap POI search
// (accurate in China, server-side signed) for GCJ-02 maps; OSM Nominatim otherwise.
// Results are always WGS-84; the caller converts to the basemap system at render.
export async function searchPlaces(query: string, system: CoordSystem): Promise<GeoResult[]> {
  const q = query.trim()
  if (q === '') return []
  if (system === 'gcj02') {
    const places = await api.geoSearch(q)
    return places.map((p) => ({ name: p.address ? `${p.name} · ${p.address}` : p.name, lat: p.lat, lon: p.lon }))
  }
  return nominatim(q)
}
