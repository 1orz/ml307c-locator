import AddIcon from '@mui/icons-material/Add'
import CloseIcon from '@mui/icons-material/Close'
import LayersIcon from '@mui/icons-material/Layers'
import MyLocationIcon from '@mui/icons-material/MyLocation'
import RemoveIcon from '@mui/icons-material/Remove'
import SearchIcon from '@mui/icons-material/Search'
import {
  Box,
  CircularProgress,
  IconButton,
  InputBase,
  List,
  ListItemButton,
  ListItemText,
  Menu,
  MenuItem,
  Paper,
  Stack,
  Typography,
  useTheme,
} from '@mui/material'
import { useCallback, useEffect, useRef, useState } from 'react'
import { loadAMap } from '../lib/amapSdk'
import { BASEMAPS, getBasemap } from '../lib/basemaps'
import { fromLngLat, toLngLat } from '../lib/coords'
import { shapeRingWgs84 } from '../lib/geo'
import { createDeviceMarkerEl, updateDeviceMarkerEl } from '../lib/marker'
import { searchPlaces, type GeoResult } from '../lib/placesearch'
import { translate } from '../lib/i18n'
import { useSettings } from '../store/settings'
import type { MapMarker, MapViewProps } from './mapTypes'

// AMap renders natively in GCJ-02; we always store/serve WGS-84 and convert at the edge.
const GCJ = 'gcj02' as const
const BEIJING: [number, number] = [116.397, 39.908]
const CLUSTER_CELL_PX = 70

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

interface ClickEvent {
  lnglat: AMap.LngLat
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

export default function AMapView({ markers, track, trackColor, fitTrack = true, autoFit = false, selected, follow = true, onSelect, geofences, draft, overlays, onMapClick, onViewport }: MapViewProps) {
  const setBasemap = useSettings((s) => s.setBasemap)
  const basemapId = useSettings((s) => s.basemapId)
  const dark = useTheme().palette.mode === 'dark'
  const darkRef = useRef(dark)

  const containerRef = useRef<HTMLDivElement>(null)
  const amapRef = useRef<typeof AMap | null>(null)
  const mapRef = useRef<AMap.Map | null>(null)
  const [ready, setReady] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const markerObjsRef = useRef<Map<string, AMap.Marker>>(new Map())
  const markerElsRef = useRef<Map<string, HTMLDivElement>>(new Map())
  const clusterObjsRef = useRef<Map<string, AMap.Marker>>(new Map())
  const clusterElsRef = useRef<Map<string, HTMLDivElement>>(new Map())
  const fenceObjsRef = useRef<AMap.Polygon[]>([])
  const draftObjRef = useRef<AMap.Polygon | null>(null)
  const overlayObjsRef = useRef<(AMap.Circle | AMap.Marker)[]>([])
  const trackObjRef = useRef<AMap.Polyline | null>(null)
  const meMarkerRef = useRef<AMap.Marker | null>(null)
  const searchMarkerRef = useRef<AMap.Marker | null>(null)
  const satLayerRef = useRef<AMap.TileLayer | null>(null)
  const roadLayerRef = useRef<AMap.TileLayer | null>(null)

  // latest props for use inside stable event handlers
  const onSelectRef = useRef(onSelect)
  const onMapClickRef = useRef(onMapClick)
  const onViewportRef = useRef(onViewport)
  const markersDataRef = useRef(markers)
  const selectedRef = useRef(selected)
  useEffect(() => {
    onSelectRef.current = onSelect
    onMapClickRef.current = onMapClick
    onViewportRef.current = onViewport
    markersDataRef.current = markers
    selectedRef.current = selected
    darkRef.current = dark
  })

  // Emit the current viewport bounds in WGS-84 (AMap bounds are GCJ-02).
  const emitViewport = useCallback(() => {
    const map = mapRef.current
    const cb = onViewportRef.current
    if (!map || !cb) return
    const b = map.getBounds()
    const sw = b.getSouthWest()
    const ne = b.getNorthEast()
    const [wLon, sLat] = fromLngLat(sw.getLng(), sw.getLat(), GCJ)
    const [eLon, nLat] = fromLngLat(ne.getLng(), ne.getLat(), GCJ)
    cb([Math.min(wLon, eLon), Math.min(sLat, nLat), Math.max(wLon, eLon), Math.max(sLat, nLat)])
  }, [])

  // Render device + cluster markers by pixel-grid clustering at the current zoom.
  // Reads refs only, so it is stable and safe to bind to map 'moveend'/'zoomend'.
  const renderMarkers = useCallback(() => {
    const map = mapRef.current
    const ns = amapRef.current
    if (!map || !ns) return
    const sel = selectedRef.current ?? null

    const buckets = new Map<string, MapMarker[]>()
    const singles: MapMarker[] = []
    for (const m of markersDataRef.current) {
      if (sel !== null && m.sn === sel) {
        singles.push(m)
        continue
      }
      const ll = toLngLat(m.lat, m.lon, GCJ)
      const px = map.lngLatToContainer(new ns.LngLat(ll[0], ll[1]))
      const key = `${String(Math.floor(px.getX() / CLUSTER_CELL_PX))}:${String(Math.floor(px.getY() / CLUSTER_CELL_PX))}`
      const arr = buckets.get(key)
      if (arr) arr.push(m)
      else buckets.set(key, [m])
    }
    const clusters: { key: string; lat: number; lon: number; items: MapMarker[] }[] = []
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

    const objs = markerObjsRef.current
    const els = markerElsRef.current
    const seen = new Set<string>()
    for (const m of singles) {
      seen.add(m.sn)
      const pos = toLngLat(m.lat, m.lon, GCJ)
      const visual = { online: m.online, selected: m.sn === sel, cog: m.cog, label: m.label, color: m.color }
      const existing = objs.get(m.sn)
      const el = els.get(m.sn)
      if (existing && el) {
        existing.setPosition(pos)
        updateDeviceMarkerEl(el, visual)
      } else {
        const node = createDeviceMarkerEl(() => onSelectRef.current?.(m.sn))
        updateDeviceMarkerEl(node, visual)
        const mk = new ns.Marker({ position: pos, content: node, anchor: 'center', title: m.label })
        map.add(mk)
        objs.set(m.sn, mk)
        els.set(m.sn, node)
      }
    }
    for (const [sn, mk] of objs) {
      if (!seen.has(sn)) {
        map.remove(mk)
        objs.delete(sn)
        els.delete(sn)
      }
    }

    const cobjs = clusterObjsRef.current
    const cels = clusterElsRef.current
    const seenC = new Set<string>()
    for (const c of clusters) {
      seenC.add(c.key)
      const pos = toLngLat(c.lat, c.lon, GCJ)
      const existing = cobjs.get(c.key)
      const el = cels.get(c.key)
      if (existing && el) {
        existing.setPosition(pos)
        setClusterCount(el, c.items.length)
      } else {
        const node = createClusterEl(c.items.length, () => { map.setZoomAndCenter(map.getZoom() + 2, pos) })
        const mk = new ns.Marker({ position: pos, content: node, anchor: 'center' })
        map.add(mk)
        cobjs.set(c.key, mk)
        cels.set(c.key, node)
      }
    }
    for (const [k, mk] of cobjs) {
      if (!seenC.has(k)) {
        map.remove(mk)
        cobjs.delete(k)
        cels.delete(k)
      }
    }
  }, [])

  const [query, setQuery] = useState('')
  const [results, setResults] = useState<GeoResult[]>([])
  const [searching, setSearching] = useState(false)
  const [searchOpen, setSearchOpen] = useState(false) // 平时收成一个图标，点击才展开搜索框
  const [menuAnchor, setMenuAnchor] = useState<HTMLElement | null>(null)

  // init the AMap instance once
  useEffect(() => {
    let cancelled = false
    loadAMap()
      .then((ns) => {
        if (cancelled || !containerRef.current) return
        amapRef.current = ns
        const initCfg = getBasemap(useSettings.getState().basemapId)
        const initStyle = initCfg.amapThemed ? (darkRef.current ? 'dark' : 'normal') : (initCfg.amapStyle ?? 'normal')
        const map = new ns.Map(containerRef.current, {
          zoom: 11,
          center: BEIJING,
          viewMode: '2D',
          mapStyle: `amap://styles/${initStyle}`,
        })
        map.on('click', (e: ClickEvent) => {
          const cb = onMapClickRef.current
          if (cb) cb(fromLngLat(e.lnglat.getLng(), e.lnglat.getLat(), GCJ))
        })
        map.on('moveend', () => { renderMarkers(); emitViewport() })
        map.on('zoomend', () => { renderMarkers(); emitViewport() })
        mapRef.current = map
        setReady(true)
        emitViewport()
      })
      .catch((err: unknown) => {
        if (!cancelled) setError(err instanceof Error ? err.message : translate('高德地图加载失败'))
      })
    return () => {
      cancelled = true
      // map.destroy() tears down all overlays; the JS bookkeeping maps are
      // component-scoped and GC'd with the component, so no manual reset needed.
      mapRef.current?.destroy()
      mapRef.current = null
      amapRef.current = null
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  // apply the official style / satellite layers for the active AMap basemap
  useEffect(() => {
    const map = mapRef.current
    const ns = amapRef.current
    if (!map || !ns || !ready) return
    const cfg = getBasemap(basemapId)
    if (cfg.amapSatellite) {
      if (!satLayerRef.current) {
        const sat = new ns.TileLayer.Satellite()
        map.add(sat)
        satLayerRef.current = sat
      }
      if (!roadLayerRef.current) {
        const road = new ns.TileLayer.RoadNet()
        map.add(road)
        roadLayerRef.current = road
      }
    } else {
      if (satLayerRef.current) {
        map.remove(satLayerRef.current)
        satLayerRef.current = null
      }
      if (roadLayerRef.current) {
        map.remove(roadLayerRef.current)
        roadLayerRef.current = null
      }
      const styleId = cfg.amapThemed ? (dark ? 'dark' : 'normal') : (cfg.amapStyle ?? 'normal')
      map.setMapStyle(`amap://styles/${styleId}`)
    }
  }, [basemapId, dark, ready])

  // device + cluster markers (re-clustered on data/selection change; pan/zoom
  // re-clustering is handled by the map 'moveend'/'zoomend' listeners)
  useEffect(() => {
    if (!ready) return
    renderMarkers()
  }, [markers, selected, ready, renderMarkers])

  // one-time auto-fit to the device cluster (replaces the fixed Beijing default)
  const didAutoFitRef = useRef(false)
  useEffect(() => {
    if (!autoFit || didAutoFitRef.current) return
    const map = mapRef.current
    if (!map || !ready || markers.length === 0 || selected != null || (track && track.length > 0)) return
    const objs = [...markerObjsRef.current.values()]
    if (objs.length === 0) return
    map.setFitView(objs, false, [80, 80, 80, 80], 15)
    didAutoFitRef.current = true
  }, [autoFit, markers, selected, ready, track])

  // fly to the selected device (only on selection change)
  useEffect(() => {
    if (selected == null) return
    const map = mapRef.current
    if (!map || !ready) return
    const m = markersDataRef.current.find((x) => x.sn === selected)
    if (!m) return
    map.setZoomAndCenter(Math.max(map.getZoom(), 16), toLngLat(m.lat, m.lon, GCJ))
  }, [selected, ready])

  // follow the selected device as it moves (recenter only). First run after a
  // selection change is skipped — the flyTo effect above handles that.
  const lastFollowRef = useRef<string | null>(null)
  useEffect(() => {
    if (selected == null) {
      lastFollowRef.current = null
      return
    }
    const map = mapRef.current
    if (!map || !ready) return
    const m = markers.find((x) => x.sn === selected)
    if (!m) return
    if (lastFollowRef.current !== selected) {
      lastFollowRef.current = selected
      return
    }
    if (!follow) return
    map.setCenter(toLngLat(m.lat, m.lon, GCJ))
  }, [markers, selected, ready, follow])

  // geofences + draft overlays
  useEffect(() => {
    const map = mapRef.current
    const ns = amapRef.current
    if (!map || !ns || !ready) return
    if (fenceObjsRef.current.length) {
      map.remove(fenceObjsRef.current)
      fenceObjsRef.current = []
    }
    const polys: AMap.Polygon[] = []
    for (const f of geofences ?? []) {
      const ring = shapeRingWgs84(f)
      if (!ring) continue
      const path = ring.map(([lon, lat]) => toLngLat(lat, lon, GCJ))
      const poly = new ns.Polygon()
      poly.setOptions({ path, strokeColor: '#3b5bdb', strokeWeight: 2, fillColor: '#3b5bdb', fillOpacity: 0.12 })
      polys.push(poly)
    }
    if (polys.length) {
      map.add(polys)
      fenceObjsRef.current = polys
    }

    if (draftObjRef.current) {
      map.remove(draftObjRef.current)
      draftObjRef.current = null
    }
    const dring = draft ? shapeRingWgs84(draft) : null
    if (dring) {
      const path = dring.map(([lon, lat]) => toLngLat(lat, lon, GCJ))
      const poly = new ns.Polygon()
      poly.setOptions({
        path,
        strokeColor: '#f57c00',
        strokeWeight: 2,
        strokeStyle: 'dashed',
        fillColor: '#f57c00',
        fillOpacity: 0.18,
      })
      map.add(poly)
      draftObjRef.current = poly
    }
  }, [geofences, draft, ready])

  // positioning-source overlays (GPS/基站/WiFi): one Circle + centre dot per source,
  // each its own colour + radius, cleared and rebuilt whenever overlays change.
  useEffect(() => {
    const map = mapRef.current
    const ns = amapRef.current
    if (!map || !ns || !ready) return
    if (overlayObjsRef.current.length) {
      map.remove(overlayObjsRef.current)
      overlayObjsRef.current = []
    }
    const objs: (AMap.Circle | AMap.Marker)[] = []
    for (const o of overlays ?? []) {
      const center = toLngLat(o.lat, o.lon, GCJ) // AMap is GCJ-02; radius is metres
      if (o.radiusM > 0) {
        const circle = new ns.Circle({
          center,
          radius: o.radiusM,
          strokeColor: o.color,
          strokeWeight: 2,
          strokeOpacity: 0.9,
          fillColor: o.color,
          fillOpacity: 0.15,
        })
        objs.push(circle)
      }
      const dot = new ns.Marker({ position: center, anchor: 'center', content: dotEl(o.color, o.label ?? '') })
      objs.push(dot)
    }
    if (objs.length) {
      map.add(objs)
      overlayObjsRef.current = objs
    }
  }, [overlays, ready])

  // history track
  useEffect(() => {
    const map = mapRef.current
    const ns = amapRef.current
    if (!map || !ns || !ready) return
    if (trackObjRef.current) {
      map.remove(trackObjRef.current)
      trackObjRef.current = null
    }
    if (track && track.length > 0) {
      const path = track.map(([lon, lat]) => toLngLat(lat, lon, GCJ))
      const line = new ns.Polyline({ path, strokeColor: trackColor ?? '#3b5bdb', strokeWeight: 4 })
      map.add(line)
      trackObjRef.current = line
      if (fitTrack) map.setFitView([line], false, [60, 60, 60, 60], 16)
    }
  }, [track, trackColor, fitTrack, ready])

  const zoomBy = useCallback((delta: number) => {
    const map = mapRef.current
    if (map) map.setZoom(map.getZoom() + delta)
  }, [])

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
      const map = mapRef.current
      const ns = amapRef.current
      if (!map || !ns) return
      const ll = toLngLat(pos.coords.latitude, pos.coords.longitude, GCJ)
      if (meMarkerRef.current) meMarkerRef.current.setPosition(ll)
      else {
        const mk = new ns.Marker({ position: ll, content: dotEl('#1a73e8', translate('我的位置')), anchor: 'center' })
        map.add(mk)
        meMarkerRef.current = mk
      }
      map.setZoomAndCenter(15, ll)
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
    searchPlaces(q, GCJ)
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
    const map = mapRef.current
    const ns = amapRef.current
    if (!map || !ns) return
    const ll = toLngLat(r.lat, r.lon, GCJ)
    if (searchMarkerRef.current) searchMarkerRef.current.setPosition(ll)
    else {
      const mk = new ns.Marker({ position: ll, content: dotEl('#e53935', translate('搜索结果')), anchor: 'center' })
      map.add(mk)
      searchMarkerRef.current = mk
    }
    map.setZoomAndCenter(14, ll)
  }, [])

  const ctrlBtnSx = { bgcolor: 'background.paper', boxShadow: 2, '&:hover': { bgcolor: 'background.paper' } } as const

  return (
    <Box sx={{ position: 'relative', width: '100%', height: '100%' }}>
      <div ref={containerRef} style={{ width: '100%', height: '100%' }} />

      {!ready && !error && (
        <Box sx={{ position: 'absolute', inset: 0, display: 'flex', alignItems: 'center', justifyContent: 'center' }}>
          <CircularProgress />
        </Box>
      )}
      {error && (
        <Box sx={{ position: 'absolute', inset: 0, display: 'flex', alignItems: 'center', justifyContent: 'center', p: 2 }}>
          <Typography color="error" variant="body2" sx={{ textAlign: 'center' }}>
            高德官方地图加载失败：{error}
            <br />
            请检查 Key / 安全密钥，或切换其它底图。
          </Typography>
        </Box>
      )}

      {/* search box (top-left): collapsed to an icon until clicked */}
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

      {/* controls (top-right): zoom, locate, basemap */}
      <Stack spacing={1} sx={{ position: 'absolute', top: 10, right: 10, zIndex: 1 }}>
        <Stack>
          <IconButton size="small" sx={{ ...ctrlBtnSx, borderRadius: '4px 4px 0 0' }} onClick={() => { zoomBy(1) }} aria-label="zoom in">
            <AddIcon fontSize="small" />
          </IconButton>
          <IconButton size="small" sx={{ ...ctrlBtnSx, borderRadius: '0 0 4px 4px' }} onClick={() => { zoomBy(-1) }} aria-label="zoom out">
            <RemoveIcon fontSize="small" />
          </IconButton>
        </Stack>
        <IconButton size="small" sx={ctrlBtnSx} onClick={locate} aria-label="locate" title={translate('回到我的位置')}>
          <MyLocationIcon fontSize="small" />
        </IconButton>
        <IconButton
          size="small"
          sx={ctrlBtnSx}
          onClick={(e) => { setMenuAnchor(e.currentTarget) }}
          aria-label="basemap"
          title={translate('切换底图')}
        >
          <LayersIcon fontSize="small" />
        </IconButton>
      </Stack>
      <Menu anchorEl={menuAnchor} open={menuAnchor !== null} onClose={() => { setMenuAnchor(null) }}>
        {BASEMAPS.map((b) => (
          <MenuItem
            key={b.id}
            selected={b.id === basemapId}
            onClick={() => {
              setBasemap(b.id)
              setMenuAnchor(null)
            }}
          >
            {b.label}
          </MenuItem>
        ))}
      </Menu>
    </Box>
  )
}
