import CloseIcon from '@mui/icons-material/Close'
import SearchIcon from '@mui/icons-material/Search'
import { Box, CircularProgress, IconButton, InputBase, List, ListItemButton, ListItemText, Paper } from '@mui/material'
import type { Feature, FeatureCollection, LineString, Point, Polygon } from 'geojson'
import maplibregl from 'maplibre-gl'
import 'maplibre-gl/dist/maplibre-gl.css'
import { useCallback, useEffect, useRef, useState } from 'react'
import type { Geofence } from '../api/types'
import { createBasemapControl, createLocateControl } from '../lib/BasemapControl'
import { getBasemap, getStyle } from '../lib/basemaps'
import { fromLngLat, toLngLat, type CoordSystem } from '../lib/coords'
import { shapeRingWgs84 } from '../lib/geo'
import { createDeviceMarkerEl, updateDeviceMarkerEl } from '../lib/marker'
import { searchPlaces, type GeoResult } from '../lib/placesearch'
import { translate } from '../lib/i18n'
import { useSettings } from '../store/settings'
import type { DraftShape, MapMarker, MapOverlay, MapViewProps } from './mapTypes'

const BEIJING: [number, number] = [116.397, 39.908]

const CLUSTER_CELL_PX = 70 // grid cell size for pixel-space clustering

interface MarkerCluster {
  key: string
  lat: number
  lon: number
  items: MapMarker[]
}

// computeClusters grid-buckets markers by screen pixel at the current zoom. Groups
// of one (and the selected device) stay individual so rich markers/heading arrows
// are preserved; crowded groups collapse into a count bubble.
function computeClusters(
  map: maplibregl.Map,
  list: MapMarker[],
  system: CoordSystem,
  selectedSn: string | null,
): { singles: MapMarker[]; clusters: MarkerCluster[] } {
  const buckets = new Map<string, MapMarker[]>()
  const singles: MapMarker[] = []
  for (const m of list) {
    if (selectedSn !== null && m.sn === selectedSn) {
      singles.push(m)
      continue
    }
    const p = map.project(toLngLat(m.lat, m.lon, system))
    const key = `${String(Math.floor(p.x / CLUSTER_CELL_PX))}:${String(Math.floor(p.y / CLUSTER_CELL_PX))}`
    const arr = buckets.get(key)
    if (arr) arr.push(m)
    else buckets.set(key, [m])
  }
  const clusters: MarkerCluster[] = []
  for (const [key, items] of buckets) {
    const only = items[0]
    if (items.length === 1 && only) {
      singles.push(only)
      continue
    }
    let lat = 0
    let lon = 0
    for (const it of items) {
      lat += it.lat
      lon += it.lon
    }
    clusters.push({ key, lat: lat / items.length, lon: lon / items.length, items })
  }
  return { singles, clusters }
}

function createClusterEl(count: number, onClick: () => void): HTMLDivElement {
  const el = document.createElement('div')
  el.style.cssText = [
    'width:34px', 'height:34px', 'border-radius:50%', 'background:#3b5bdb', 'color:#fff',
    'display:flex', 'align-items:center', 'justify-content:center', 'font-size:13px',
    'font-weight:600', 'border:3px solid #fff', 'box-shadow:0 1px 6px rgba(0,0,0,.4)', 'cursor:pointer',
  ].join(';')
  const span = document.createElement('span')
  span.dataset.role = 'count'
  span.textContent = String(count)
  el.appendChild(span)
  el.addEventListener('click', onClick)
  return el
}

function setClusterCount(el: HTMLElement, count: number): void {
  const s = el.querySelector<HTMLSpanElement>('[data-role="count"]')
  if (s) s.textContent = String(count)
}

function dotEl(color: string, title: string): HTMLDivElement {
  const el = document.createElement('div')
  el.style.cssText = [
    'width:14px',
    'height:14px',
    'border-radius:50%',
    `background:${color}`,
    'border:3px solid #fff',
    `box-shadow:0 0 0 4px ${color}40`,
  ].join(';')
  el.title = title
  return el
}

function emptyFC<T extends LineString | Polygon | Point>(): FeatureCollection<T> {
  return { type: 'FeatureCollection', features: [] }
}

function fencesFC(geofences: Geofence[] | undefined, system: CoordSystem): FeatureCollection<Polygon> {
  const features: Feature<Polygon>[] = []
  for (const f of geofences ?? []) {
    const ring = shapeRingWgs84(f)
    if (!ring) continue
    const coords = ring.map(([lon, lat]) => toLngLat(lat, lon, system))
    features.push({ type: 'Feature', properties: { name: f.name }, geometry: { type: 'Polygon', coordinates: [coords] } })
  }
  return { type: 'FeatureCollection', features }
}

function draftFC(draft: DraftShape | null | undefined, system: CoordSystem): FeatureCollection<Polygon> {
  if (!draft) return emptyFC<Polygon>()
  const ring = shapeRingWgs84(draft)
  if (!ring) return emptyFC<Polygon>()
  const coords = ring.map(([lon, lat]) => toLngLat(lat, lon, system))
  return { type: 'FeatureCollection', features: [{ type: 'Feature', properties: {}, geometry: { type: 'Polygon', coordinates: [coords] } }] }
}

// overlaysFC builds one accuracy-circle Polygon per overlay, carrying its colour as
// a feature property so the layer paint can data-drive fill/line colour.
function overlaysFC(overlays: MapOverlay[] | undefined, system: CoordSystem): FeatureCollection<Polygon> {
  const features: Feature<Polygon>[] = []
  for (const o of overlays ?? []) {
    const ring = shapeRingWgs84({ kind: 'circle', center: [o.lon, o.lat], radius_m: o.radiusM })
    if (!ring) continue
    const coords = ring.map(([lon, lat]) => toLngLat(lat, lon, system))
    features.push({ type: 'Feature', properties: { color: o.color }, geometry: { type: 'Polygon', coordinates: [coords] } })
  }
  return { type: 'FeatureCollection', features }
}

// overlayCentersFC builds one centre Point per overlay (drawn on top of the circle).
function overlayCentersFC(overlays: MapOverlay[] | undefined, system: CoordSystem): FeatureCollection<Point> {
  const features: Feature<Point>[] = []
  for (const o of overlays ?? []) {
    const [lng, lat] = toLngLat(o.lat, o.lon, system)
    features.push({ type: 'Feature', properties: { color: o.color }, geometry: { type: 'Point', coordinates: [lng, lat] } })
  }
  return { type: 'FeatureCollection', features }
}

function ensureLayers(map: maplibregl.Map) {
  if (!map.getSource('track')) map.addSource('track', { type: 'geojson', data: emptyFC<LineString>() })
  if (!map.getLayer('track-line')) {
    map.addLayer({ id: 'track-line', type: 'line', source: 'track', paint: { 'line-color': '#3b5bdb', 'line-width': 4 } })
  }
  if (!map.getSource('fences')) map.addSource('fences', { type: 'geojson', data: emptyFC<Polygon>() })
  if (!map.getLayer('fences-fill')) {
    map.addLayer({ id: 'fences-fill', type: 'fill', source: 'fences', paint: { 'fill-color': '#3b5bdb', 'fill-opacity': 0.12 } })
  }
  if (!map.getLayer('fences-line')) {
    map.addLayer({ id: 'fences-line', type: 'line', source: 'fences', paint: { 'line-color': '#3b5bdb', 'line-width': 2 } })
  }
  if (!map.getSource('draft')) map.addSource('draft', { type: 'geojson', data: emptyFC<Polygon>() })
  if (!map.getLayer('draft-fill')) {
    map.addLayer({ id: 'draft-fill', type: 'fill', source: 'draft', paint: { 'fill-color': '#f57c00', 'fill-opacity': 0.18 } })
  }
  if (!map.getLayer('draft-line')) {
    map.addLayer({
      id: 'draft-line',
      type: 'line',
      source: 'draft',
      paint: { 'line-color': '#f57c00', 'line-width': 2, 'line-dasharray': [2, 1] },
    })
  }
  // Positioning-source overlays (GPS/基站/WiFi): colour data-driven per feature, so a
  // single source renders every source's accuracy circle + centre dot at once. Added
  // after draft so they sit on top of fences/draft; device markers are HTML and float
  // above all GL layers regardless.
  if (!map.getSource('overlays')) map.addSource('overlays', { type: 'geojson', data: emptyFC<Polygon>() })
  if (!map.getLayer('overlays-fill')) {
    map.addLayer({ id: 'overlays-fill', type: 'fill', source: 'overlays', paint: { 'fill-color': ['get', 'color'], 'fill-opacity': 0.15 } })
  }
  if (!map.getLayer('overlays-line')) {
    map.addLayer({ id: 'overlays-line', type: 'line', source: 'overlays', paint: { 'line-color': ['get', 'color'], 'line-width': 2 } })
  }
  if (!map.getSource('overlay-centers')) map.addSource('overlay-centers', { type: 'geojson', data: emptyFC<Point>() })
  if (!map.getLayer('overlay-centers-dot')) {
    map.addLayer({
      id: 'overlay-centers-dot',
      type: 'circle',
      source: 'overlay-centers',
      paint: { 'circle-radius': 5, 'circle-color': ['get', 'color'], 'circle-stroke-color': '#fff', 'circle-stroke-width': 2 },
    })
  }
}

function setSource(map: maplibregl.Map, id: string, data: FeatureCollection<LineString | Polygon | Point>) {
  const src = map.getSource(id)
  if (src instanceof maplibregl.GeoJSONSource) src.setData(data)
}

function drawTrack(map: maplibregl.Map, track: [number, number][] | undefined, system: CoordSystem, fit: boolean, color?: string) {
  // Colour the track line with the selected device's identity colour.
  if (map.getLayer('track-line')) map.setPaintProperty('track-line', 'line-color', color ?? '#3b5bdb')
  if (!track || track.length === 0) {
    setSource(map, 'track', emptyFC<LineString>())
    return
  }
  const coords = track.map(([lon, lat]) => toLngLat(lat, lon, system))
  setSource(map, 'track', {
    type: 'FeatureCollection',
    features: [{ type: 'Feature', geometry: { type: 'LineString', coordinates: coords }, properties: {} }],
  })
  const first = coords[0]
  if (!first || !fit) return
  const bounds = new maplibregl.LngLatBounds(first, first)
  for (const c of coords) bounds.extend(c)
  map.fitBounds(bounds, { padding: 60, maxZoom: 16 })
}

export default function MapLibreView({ markers, track, trackColor, fitTrack = true, autoFit = false, selected, follow = true, onSelect, geofences, draft, overlays, onMapClick, onViewport }: MapViewProps) {
  const basemapId = useSettings((s) => s.basemapId)
  const tiandituKey = useSettings((s) => s.tiandituKey)
  const system = getBasemap(basemapId).system

  const containerRef = useRef<HTMLDivElement>(null)
  const mapRef = useRef<maplibregl.Map | null>(null)
  const deviceMarkersRef = useRef<Map<string, maplibregl.Marker>>(new Map())
  const clusterMarkersRef = useRef<Map<string, maplibregl.Marker>>(new Map())
  const readyRef = useRef(false)
  const trackRef = useRef(track)
  const trackColorRef = useRef(trackColor)
  const systemRef = useRef(system)
  const geofencesRef = useRef(geofences)
  const draftRef = useRef(draft)
  const overlaysRef = useRef(overlays)
  const clickRef = useRef(onMapClick)
  const viewportRef = useRef(onViewport)
  const markersDataRef = useRef(markers)
  const fitTrackRef = useRef(fitTrack)
  const selectedRef = useRef(selected)
  const onSelectRef = useRef(onSelect)
  useEffect(() => {
    trackRef.current = track
    trackColorRef.current = trackColor
    systemRef.current = system
    geofencesRef.current = geofences
    draftRef.current = draft
    overlaysRef.current = overlays
    clickRef.current = onMapClick
    viewportRef.current = onViewport
    markersDataRef.current = markers
    fitTrackRef.current = fitTrack
    selectedRef.current = selected
    onSelectRef.current = onSelect
  })

  // Emit the current viewport bounds in WGS-84 (converted from the basemap's system).
  const emitViewport = useCallback(() => {
    const map = mapRef.current
    const cb = viewportRef.current
    if (!map || !cb) return
    const b = map.getBounds()
    const [wLon, sLat] = fromLngLat(b.getWest(), b.getSouth(), systemRef.current)
    const [eLon, nLat] = fromLngLat(b.getEast(), b.getNorth(), systemRef.current)
    cb([Math.min(wLon, eLon), Math.min(sLat, nLat), Math.max(wLon, eLon), Math.max(sLat, nLat)])
  }, [])

  // Render device + cluster markers from the current data at the current zoom.
  // Reads refs only, so it is stable and safe to bind to map 'moveend'.
  const renderMarkers = useCallback(() => {
    const map = mapRef.current
    if (!map) return
    const sys = systemRef.current
    const sel = selectedRef.current ?? null
    const { singles, clusters } = computeClusters(map, markersDataRef.current, sys, sel)

    const dev = deviceMarkersRef.current
    const seen = new Set<string>()
    for (const m of singles) {
      seen.add(m.sn)
      const lngLat = toLngLat(m.lat, m.lon, sys)
      const visual = { online: m.online, selected: m.sn === sel, cog: m.cog, label: m.label, color: m.color }
      const prev = dev.get(m.sn)
      if (prev) {
        prev.setLngLat(lngLat)
        updateDeviceMarkerEl(prev.getElement() as HTMLDivElement, visual)
      } else {
        const el = createDeviceMarkerEl(() => { onSelectRef.current?.(m.sn) })
        updateDeviceMarkerEl(el, visual)
        dev.set(m.sn, new maplibregl.Marker({ element: el }).setLngLat(lngLat).addTo(map))
      }
    }
    for (const [sn, marker] of dev) {
      if (!seen.has(sn)) {
        marker.remove()
        dev.delete(sn)
      }
    }

    const cl = clusterMarkersRef.current
    const seenC = new Set<string>()
    for (const c of clusters) {
      seenC.add(c.key)
      const lngLat = toLngLat(c.lat, c.lon, sys)
      const prev = cl.get(c.key)
      if (prev) {
        prev.setLngLat(lngLat)
        setClusterCount(prev.getElement(), c.items.length)
      } else {
        const el = createClusterEl(c.items.length, () => { map.flyTo({ center: lngLat, zoom: map.getZoom() + 2 }) })
        cl.set(c.key, new maplibregl.Marker({ element: el }).setLngLat(lngLat).addTo(map))
      }
    }
    for (const [k, marker] of cl) {
      if (!seenC.has(k)) {
        marker.remove()
        cl.delete(k)
      }
    }
  }, [])

  const mePosRef = useRef<{ lat: number; lon: number } | null>(null)
  const meMarkerRef = useRef<maplibregl.Marker | null>(null)
  const searchPosRef = useRef<{ lat: number; lon: number } | null>(null)
  const searchMarkerRef = useRef<maplibregl.Marker | null>(null)

  const [query, setQuery] = useState('')
  const [results, setResults] = useState<GeoResult[]>([])
  const [searching, setSearching] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false) // 平时收成一个图标，点击才展开搜索框

  const locate = useCallback(() => {
    // 浏览器只在安全上下文(HTTPS/localhost)开放 geolocation：HTTP 页面调用会
    // 静默失败且不弹权限框，必须显式提示，否则按钮看起来"点了没反应"。
    if (!('geolocation' in navigator)) {
      window.alert(translate('当前浏览器不支持定位'))
      return
    }
    if (!window.isSecureContext) {
      window.alert(translate('浏览器仅在 HTTPS 页面允许获取位置（当前为 HTTP 访问）'))
      return
    }
    navigator.geolocation.getCurrentPosition((pos) => {
      const lat = pos.coords.latitude
      const lon = pos.coords.longitude
      mePosRef.current = { lat, lon }
      const map = mapRef.current
      if (!map) return
      const ll = toLngLat(lat, lon, systemRef.current)
      if (meMarkerRef.current) meMarkerRef.current.setLngLat(ll)
      else meMarkerRef.current = new maplibregl.Marker({ element: dotEl('#1a73e8', translate('我的位置')) }).setLngLat(ll).addTo(map)
      map.flyTo({ center: ll, zoom: 15 })
    }, (err) => {
      window.alert(translate(err.code === err.PERMISSION_DENIED
        ? '定位权限被拒绝：请在浏览器设置中允许本站访问位置'
        : '获取位置失败，请稍后重试'))
    }, { enableHighAccuracy: true, timeout: 10000 })
  }, [])

  const runSearch = useCallback(() => {
    const q = query.trim()
    if (q === '') return
    setSearching(true)
    searchPlaces(q, systemRef.current)
      .then(setResults)
      .catch(() => {
        setResults([])
      })
      .finally(() => {
        setSearching(false)
      })
  }, [query])

  const pick = useCallback((r: GeoResult) => {
    setResults([])
    setSearchOpen(false)   // 选中结果后收起，避免遮挡地图
    setQuery(r.name)
    searchPosRef.current = { lat: r.lat, lon: r.lon }
    const map = mapRef.current
    if (!map) return
    const ll = toLngLat(r.lat, r.lon, systemRef.current)
    if (searchMarkerRef.current) searchMarkerRef.current.setLngLat(ll)
    else searchMarkerRef.current = new maplibregl.Marker({ element: dotEl('#e53935', translate('搜索结果')) }).setLngLat(ll).addTo(map)
    map.flyTo({ center: ll, zoom: 14 })
  }, [])

  // init map once
  useEffect(() => {
    if (!containerRef.current) return
    const map = new maplibregl.Map({
      container: containerRef.current,
      style: getStyle(getBasemap(basemapId), tiandituKey),
      center: BEIJING,
      zoom: 11,
    })
    map.addControl(new maplibregl.NavigationControl({}), 'top-right')
    map.addControl(createLocateControl(locate), 'top-right')
    map.addControl(new maplibregl.FullscreenControl({}), 'top-right')
    map.addControl(createBasemapControl(), 'top-right')
    map.addControl(new maplibregl.ScaleControl({}), 'bottom-left')
    map.on('load', () => {
      ensureLayers(map)
      readyRef.current = true
      drawTrack(map, trackRef.current, systemRef.current, fitTrackRef.current, trackColorRef.current)
      setSource(map, 'fences', fencesFC(geofencesRef.current, systemRef.current))
      setSource(map, 'draft', draftFC(draftRef.current, systemRef.current))
      setSource(map, 'overlays', overlaysFC(overlaysRef.current, systemRef.current))
      setSource(map, 'overlay-centers', overlayCentersFC(overlaysRef.current, systemRef.current))
      renderMarkers()
      emitViewport()
    })
    // re-cluster + report the viewport whenever the view changes (pan/zoom)
    map.on('moveend', () => { renderMarkers(); emitViewport() })
    map.on('click', (e) => {
      const cb = clickRef.current
      if (cb) cb(fromLngLat(e.lngLat.lng, e.lngLat.lat, systemRef.current))
    })
    mapRef.current = map
    return () => {
      map.remove()
      mapRef.current = null
      readyRef.current = false
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // swap basemap style when settings change
  const firstStyleRef = useRef(true)
  useEffect(() => {
    if (firstStyleRef.current) {
      firstStyleRef.current = false
      return
    }
    const map = mapRef.current
    if (!map) return
    readyRef.current = false
    map.setStyle(getStyle(getBasemap(basemapId), tiandituKey))
    void map.once('styledata', () => {
      ensureLayers(map)
      readyRef.current = true
      drawTrack(map, trackRef.current, systemRef.current, fitTrackRef.current, trackColorRef.current)
      setSource(map, 'fences', fencesFC(geofencesRef.current, systemRef.current))
      setSource(map, 'draft', draftFC(draftRef.current, systemRef.current))
      setSource(map, 'overlays', overlaysFC(overlaysRef.current, systemRef.current))
      setSource(map, 'overlay-centers', overlayCentersFC(overlaysRef.current, systemRef.current))
    })
  }, [basemapId, tiandituKey])

  // device + cluster markers (re-clustered here on data/selection/projection change;
  // pan/zoom re-clustering is handled by the map 'moveend' listener)
  useEffect(() => {
    const map = mapRef.current
    if (!map) return
    renderMarkers()
    const me = mePosRef.current
    if (me && meMarkerRef.current) meMarkerRef.current.setLngLat(toLngLat(me.lat, me.lon, system))
    const sp = searchPosRef.current
    if (sp && searchMarkerRef.current) searchMarkerRef.current.setLngLat(toLngLat(sp.lat, sp.lon, system))
  }, [markers, selected, onSelect, system, renderMarkers])

  // fly to the selected device (only on selection change, not on position refresh)
  useEffect(() => {
    if (selected == null) return
    const map = mapRef.current
    if (!map) return
    const m = markersDataRef.current.find((x) => x.sn === selected)
    if (!m) return
    map.flyTo({ center: toLngLat(m.lat, m.lon, systemRef.current), zoom: Math.max(map.getZoom(), 16) })
  }, [selected])

  // follow the selected device as it moves (pan only, keep zoom). The first run
  // after a selection change is skipped — the flyTo effect above handles that.
  const lastFollowRef = useRef<string | null>(null)
  useEffect(() => {
    if (selected == null) {
      lastFollowRef.current = null
      return
    }
    const map = mapRef.current
    if (!map) return
    const m = markers.find((x) => x.sn === selected)
    if (!m) return
    if (lastFollowRef.current !== selected) {
      lastFollowRef.current = selected
      return
    }
    if (!follow) return
    map.panTo(toLngLat(m.lat, m.lon, system), { duration: 600 })
  }, [markers, selected, system, follow])

  // history track / live trail
  useEffect(() => {
    const map = mapRef.current
    if (!map || !readyRef.current) return
    drawTrack(map, track, system, fitTrack, trackColor)
  }, [track, trackColor, system, fitTrack])

  // one-time auto-fit to the device cluster (replaces the fixed Beijing default)
  const didAutoFitRef = useRef(false)
  useEffect(() => {
    if (!autoFit || didAutoFitRef.current) return
    const map = mapRef.current
    if (!map || markers.length === 0 || selected != null || (track && track.length > 0)) return
    const pts = markers.map((m) => toLngLat(m.lat, m.lon, system))
    const first = pts[0]
    if (!first) return
    const bounds = new maplibregl.LngLatBounds(first, first)
    for (const c of pts) bounds.extend(c)
    map.fitBounds(bounds, { padding: 80, maxZoom: 15 })
    didAutoFitRef.current = true
  }, [autoFit, markers, selected, system, track])

  // geofences + draft + positioning-source overlays
  useEffect(() => {
    const map = mapRef.current
    if (!map || !readyRef.current) return
    setSource(map, 'fences', fencesFC(geofences, system))
    setSource(map, 'draft', draftFC(draft, system))
    setSource(map, 'overlays', overlaysFC(overlays, system))
    setSource(map, 'overlay-centers', overlayCentersFC(overlays, system))
  }, [geofences, draft, overlays, system])

  return (
    <Box sx={{ position: 'relative', width: '100%', height: '100%' }}>
      <div ref={containerRef} style={{ width: '100%', height: '100%' }} />
      {searchOpen ? (
        <Paper
          elevation={3}
          sx={{ position: 'absolute', top: 10, left: 10, width: 280, maxWidth: '70vw', zIndex: 1, overflow: 'hidden' }}
        >
          <Box sx={{ display: 'flex', alignItems: 'center', px: 1 }}>
            <InputBase
              autoFocus
              sx={{ flex: 1, py: 0.5 }}
              placeholder={translate('搜索地点…')}
              value={query}
              onChange={(e) => {
                setQuery(e.target.value)
              }}
              onKeyDown={(e) => {
                if (e.key === 'Enter') runSearch()
              }}
            />
            {searching ? (
              <CircularProgress size={20} sx={{ mr: 1 }} />
            ) : (
              <IconButton size="small" onClick={runSearch} aria-label="search">
                <SearchIcon fontSize="small" />
              </IconButton>
            )}
            <IconButton size="small" onClick={() => { setSearchOpen(false); setResults([]) }} aria-label="close search">
              <CloseIcon fontSize="small" />
            </IconButton>
          </Box>
          {results.length > 0 && (
            <List dense sx={{ maxHeight: 240, overflow: 'auto', borderTop: 1, borderColor: 'divider' }}>
              {results.map((r, i) => (
                <ListItemButton
                  key={`${r.name}-${String(i)}`}
                  onClick={() => {
                    pick(r)
                  }}
                >
                  <ListItemText primary={r.name} slotProps={{ primary: { variant: 'body2', noWrap: true } }} />
                </ListItemButton>
              ))}
            </List>
          )}
        </Paper>
      ) : (
        <Paper elevation={3} sx={{ position: 'absolute', top: 10, left: 10, zIndex: 1 }}>
          <IconButton size="small" onClick={() => { setSearchOpen(true) }} aria-label="open search">
            <SearchIcon fontSize="small" />
          </IconButton>
        </Paper>
      )}
    </Box>
  )
}
