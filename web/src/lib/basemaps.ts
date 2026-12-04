import type { StyleSpecification } from 'maplibre-gl'
import type { CoordSystem } from './coords'

export interface Basemap {
  id: string
  label: string
  system: CoordSystem
  needsKey?: 'tianditu'
  engine?: 'amap' // rendered by the AMap JS API instead of MapLibre
  amapStyle?: string // AMap JS API official style id (amap://styles/<id>)
  amapSatellite?: boolean // AMap JS API satellite imagery + roadnet labels
  amapThemed?: boolean // follow the app light/dark theme (normal by day, 幻影黑 by night)
  note?: string
}

const OSM: Basemap = { id: 'osm', label: 'OpenStreetMap', system: 'wgs84' }

export const BASEMAPS: Basemap[] = [
  { id: 'amap-js', label: '高德官方·标准', system: 'gcj02', engine: 'amap', amapThemed: true, note: '官方 JS API，随明暗主题自动日/夜' },
  { id: 'amap-js-sat', label: '高德官方·卫星', system: 'gcj02', engine: 'amap', amapSatellite: true },
  { id: 'amap', label: '高德·标准（免key）', system: 'gcj02' },
  { id: 'amap-sat', label: '高德·卫星（免key）', system: 'gcj02' },
  { id: 'tianditu', label: '天地图', system: 'wgs84', needsKey: 'tianditu', note: '需要免费 tk（tianditu.gov.cn 申请）' },
  OSM,
  { id: 'google', label: 'Google 地图', system: 'gcj02', note: '非官方瓦片 · 国内通常不可访问' },
]

export function getBasemap(id: string): Basemap {
  return BASEMAPS.find((b) => b.id === id) ?? OSM
}

function rasterStyle(sources: { tiles: string[]; maxzoom?: number; attribution?: string }[]): StyleSpecification {
  const style: StyleSpecification = { version: 8, sources: {}, layers: [] }
  sources.forEach((s, i) => {
    const id = `src${String(i)}`
    style.sources[id] = {
      type: 'raster',
      tiles: s.tiles,
      tileSize: 256,
      maxzoom: s.maxzoom ?? 19,
      attribution: s.attribution ?? '',
    }
    style.layers.push({ id: `layer${String(i)}`, type: 'raster', source: id })
  })
  return style
}

function subs(prefixes: string[], make: (p: string) => string): string[] {
  return prefixes.map(make)
}

// Keyless raster tiles (scl=1 keeps POI/road labels; standard DPI). For a crisp,
// fully-labelled official map use the JS-API basemap ('amap-js') instead.
const AMAP = subs(['1', '2', '3', '4'], (s) =>
  `https://wprd0${s}.is.autonavi.com/appmaptile?lang=zh_cn&size=1&scl=1&style=7&x={x}&y={y}&z={z}`,
)
const AMAP_SAT = subs(['1', '2', '3', '4'], (s) =>
  `https://webst0${s}.is.autonavi.com/appmaptile?style=6&x={x}&y={y}&z={z}`,
)
const AMAP_ROAD = subs(['1', '2', '3', '4'], (s) =>
  `https://wprd0${s}.is.autonavi.com/appmaptile?lang=zh_cn&size=1&scl=1&style=8&x={x}&y={y}&z={z}`,
)
const GOOGLE = subs(['0', '1', '2', '3'], (s) => `https://mt${s}.google.com/vt/lyrs=m&hl=zh-CN&x={x}&y={y}&z={z}`)
const OSM_TILES = ['a', 'b', 'c'].map((s) => `https://${s}.tile.openstreetmap.org/{z}/{x}/{y}.png`)

function tianditu(layer: string, key: string): string[] {
  return ['0', '1', '2', '3', '4', '5', '6', '7'].map(
    (s) => `https://t${s}.tianditu.gov.cn/DataServer?T=${layer}&x={x}&y={y}&l={z}&tk=${key}`,
  )
}

function osmStyle(): StyleSpecification {
  return rasterStyle([{ tiles: OSM_TILES, maxzoom: 19, attribution: '© OpenStreetMap contributors' }])
}

// getStyle builds the MapLibre style for the chosen basemap. If a basemap needs a
// key that is not set (Tianditu), it falls back to OpenStreetMap.
export function getStyle(basemap: Basemap, tiandituKey: string): StyleSpecification {
  switch (basemap.id) {
    case 'amap':
      return rasterStyle([{ tiles: AMAP, maxzoom: 18, attribution: '© 高德地图 AutoNavi' }])
    case 'amap-sat':
      return rasterStyle([
        { tiles: AMAP_SAT, maxzoom: 18, attribution: '© 高德地图 AutoNavi' },
        { tiles: AMAP_ROAD, maxzoom: 18 },
      ])
    case 'google':
      return rasterStyle([{ tiles: GOOGLE, maxzoom: 20, attribution: '© Google' }])
    case 'tianditu':
      if (!tiandituKey) return osmStyle()
      return rasterStyle([
        { tiles: tianditu('vec_w', tiandituKey), maxzoom: 18, attribution: '© 天地图' },
        { tiles: tianditu('cva_w', tiandituKey), maxzoom: 18 },
      ])
    case 'osm':
    default:
      return osmStyle()
  }
}
