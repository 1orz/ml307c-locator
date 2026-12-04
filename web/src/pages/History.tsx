import PauseIcon from '@mui/icons-material/Pause'
import PlayArrowIcon from '@mui/icons-material/PlayArrow'
import {
  Box,
  Button,
  FormControl,
  FormControlLabel,
  IconButton,
  InputLabel,
  MenuItem,
  Paper,
  Select,
  Slider,
  Stack,
  Switch,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from '@mui/material'
import { DateTimePicker } from '@mui/x-date-pickers'
import { useQuery } from '@tanstack/react-query'
import dayjs, { type Dayjs } from 'dayjs'
import { useEffect, useMemo, useState } from 'react'
import { api } from '../api/client'
import type { TrackPoint } from '../api/types'
import { srcColor, srcLabel } from '../lib/sources'
import { useT } from '../lib/i18n'
import MapView, { type MapMarker, type MapOverlay } from '../components/MapView'

interface Range {
  from: number
  to: number
}

// haversineM returns the great-circle distance between two WGS-84 points in metres.
function haversineM(lat1: number, lon1: number, lat2: number, lon2: number): number {
  const R = 6371000
  const toRad = (d: number) => (d * Math.PI) / 180
  const dLat = toRad(lat2 - lat1)
  const dLon = toRad(lon2 - lon1)
  const a = Math.sin(dLat / 2) ** 2 + Math.cos(toRad(lat1)) * Math.cos(toRad(lat2)) * Math.sin(dLon / 2) ** 2
  return 2 * R * Math.asin(Math.min(1, Math.sqrt(a)))
}

function fmtDur(sec: number): string {
  if (sec <= 0) return '0 分'
  const h = Math.floor(sec / 3600)
  const m = Math.floor((sec % 3600) / 60)
  return h > 0 ? `${String(h)} 时 ${String(m)} 分` : `${String(m)} 分`
}

export default function History() {
  const t = useT()
  const devices = useQuery({ queryKey: ['devices'], queryFn: () => api.listDevices() })
  const [deviceId, setDeviceId] = useState('')
  const [from, setFrom] = useState<Dayjs>(() => dayjs().subtract(1, 'day'))
  const [to, setTo] = useState<Dayjs>(() => dayjs())
  const [range, setRange] = useState<Range | null>(null)
  const [idx, setIdx] = useState(0)
  const [playing, setPlaying] = useState(false)
  const [snap, setSnap] = useState(false)
  const [speed, setSpeed] = useState(1) // playback speed multiplier
  const [showCell, setShowCell] = useState(false) // overlay 基站 fixes for the window
  const [showWifi, setShowWifi] = useState(false) // overlay WiFi fixes for the window

  const track = useQuery({
    queryKey: ['track', deviceId, range],
    queryFn: () => api.track(deviceId, range?.from ?? 0, range?.to ?? 0),
    enabled: deviceId !== '' && range !== null,
  })

  const snapped = useQuery({
    queryKey: ['track-snapped', deviceId, range],
    queryFn: () => api.trackSnapped(deviceId, range?.from ?? 0, range?.to ?? 0),
    enabled: snap && deviceId !== '' && range !== null,
  })

  // Historical 基站/WiFi fixes for the window — shown as independent overlay circles,
  // separate from the (now pure GNSS) track line, so a past cell/WiFi position can be
  // inspected for any moment in the range.
  const lbs = useQuery({
    queryKey: ['lbs-history', deviceId, range],
    queryFn: () => api.listLbs(deviceId, range?.from ?? 0, range?.to ?? 0, 500),
    enabled: (showCell || showWifi) && deviceId !== '' && range !== null,
  })
  const lbsOverlays = useMemo<MapOverlay[]>(() => {
    const out: MapOverlay[] = []
    for (const l of lbs.data ?? []) {
      if (!l.ok || l.lat == null || l.lon == null) continue
      if (l.src === 'cell' && !showCell) continue
      if (l.src === 'wifi' && !showWifi) continue
      if (l.src !== 'cell' && l.src !== 'wifi') continue
      const when = dayjs.unix(l.scan_at ? dayjs(l.scan_at).unix() : dayjs(l.created_at).unix()).format('MM-DD HH:mm')
      out.push({
        id: `lbs-${String(l.id)}`, lat: l.lat, lon: l.lon, radiusM: l.radius ?? 0,
        color: srcColor(l.src), label: `${srcLabel(l.src)} ${when} ±${String(l.radius ?? 0)}m`,
      })
    }
    return out
  }, [lbs.data, showCell, showWifi])

  const points = useMemo(() => track.data ?? [], [track.data])

  // Trip statistics computed from the (possibly downsampled) points shown.
  const stats = useMemo(() => {
    if (points.length === 0) return null
    let dist = 0
    let maxSpd = 0
    let prev: TrackPoint | null = null
    for (const p of points) {
      const spd = p.spd ?? 0
      if (spd > maxSpd) maxSpd = spd
      if (prev) dist += haversineM(prev.lat, prev.lon, p.lat, p.lon)
      prev = p
    }
    const first = points[0]
    const last = points[points.length - 1]
    const dur = first && last ? last.ts - first.ts : 0
    return { distKm: dist / 1000, durS: dur, maxSpd, avgSpd: dur > 0 ? (dist / dur) * 3.6 : 0 }
  }, [points])

  const doExport = (format: 'csv' | 'gpx' | 'kml') => {
    if (range === null || deviceId === '') return
    const mime = format === 'gpx'
      ? 'application/gpx+xml'
      : format === 'kml'
        ? 'application/vnd.google-earth.kml+xml'
        : 'text/csv;charset=utf-8'
    void api
      .exportTrack(deviceId, range.from, range.to, format)
      .then((text) => {
        const blob = new Blob([text], { type: mime })
        const url = URL.createObjectURL(blob)
        const a = document.createElement('a')
        a.href = url
        a.download = `track-${deviceId}.${format}`
        a.click()
        URL.revokeObjectURL(url)
      })
      .catch(() => undefined)
  }

  const rawCoords = useMemo<[number, number][]>(() => points.map((p) => [p.lon, p.lat]), [points])
  // road-corrected polyline when enabled; the playhead still follows raw GPS points
  const coords = snap && (snapped.data?.length ?? 0) > 0 ? (snapped.data ?? rawCoords) : rawCoords

  useEffect(() => {
    if (!playing || points.length === 0) return
    const timer = window.setInterval(() => {
      setIdx((i) => {
        if (i + 1 >= points.length) {
          setPlaying(false)
          return i
        }
        return i + 1
      })
    }, Math.round(400 / speed))
    return () => {
      window.clearInterval(timer)
    }
  }, [playing, points.length, speed])

  // Stop-point detection: aggregate consecutive near-stationary points (speed < 2
  // km/h or <30 m of drift) lasting at least 3 minutes into a single dwell marker.
  const stops = useMemo<MapMarker[]>(() => {
    const out: MapMarker[] = []
    const MIN_DWELL_S = 180
    let i = 0
    while (i < points.length) {
      const start = points[i]
      if (!start) break
      let j = i
      let sumLat = 0
      let sumLon = 0
      let n = 0
      while (j < points.length) {
        const q = points[j]
        if (!q) break
        const moving = (q.spd ?? 0) >= 2 || haversineM(start.lat, start.lon, q.lat, q.lon) > 30
        if (moving) break
        sumLat += q.lat
        sumLon += q.lon
        n++
        j++
      }
      const last = points[j - 1]
      if (n >= 2 && last && last.ts - start.ts >= MIN_DWELL_S) {
        const mins = Math.round((last.ts - start.ts) / 60)
        out.push({ sn: `stop-${String(start.ts)}`, lat: sumLat / n, lon: sumLon / n, label: `${t('停留')} ${String(mins)} ${t('分')}`, online: false })
        i = j
      } else {
        i = i + 1
      }
    }
    return out
  }, [points, t])

  const clampedIdx = points.length > 0 ? Math.min(idx, points.length - 1) : 0
  const head = points[clampedIdx]
  const headMarker: MapMarker[] = head
    ? [{ sn: 'playhead', lat: head.lat, lon: head.lon, label: t('回放位置'), online: true }]
    : []

  // Per-point readout, mirroring the live map bubble. Raw points carry the full set
  // (altitude / satellites / HDOP / fix type); 1m-aggregated points only time+speed.
  const fixLabel = (f?: string): string =>
    f === '3d' ? t('3D 卫星') : f === '2d' ? t('2D 卫星') : f === 'lbs' ? t('基站/WiFi') : f ?? ''
  const headRows: [string, string][] = head
    ? ([
        [t('时间'), dayjs.unix(head.ts).format('YYYY-MM-DD HH:mm:ss')],
        [t('速度'), `${(head.spd ?? 0).toFixed(1)} km/h`],
        [t('航向'), head.cog != null ? `${String(Math.round(head.cog))}°` : ''],
        [t('海拔'), head.alt ? `${head.alt.toFixed(1)} m` : ''],
        [t('卫星'), head.sat ? String(head.sat) : ''],
        [t('精度'), head.hdop ? `HDOP ${head.hdop.toFixed(1)}` : ''],
        [t('定位'), fixLabel(head.fix)],
        [t('纬度'), head.lat.toFixed(6)],
        [t('经度'), head.lon.toFixed(6)],
      ].filter(([, v]) => v !== '') as [string, string][])
    : []

  const load = () => {
    setIdx(0)
    setPlaying(false)
    setRange({ from: from.unix(), to: to.unix() })
  }

  return (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <Stack direction="row" spacing={2} sx={{ p: 2, flexWrap: 'wrap', alignItems: 'center' }}>
        <FormControl size="small" sx={{ minWidth: 200 }}>
          <InputLabel id="dev-label">{t('设备')}</InputLabel>
          <Select
            labelId="dev-label"
            label={t('设备')}
            value={deviceId}
            onChange={(e) => {
              // switching device: drop any stale playhead/running playback
              setDeviceId(e.target.value)
              setIdx(0)
              setPlaying(false)
            }}
          >
            {(devices.data ?? []).map((d) => (
              <MenuItem key={d.id} value={d.id}>
                {d.name || d.sn}
              </MenuItem>
            ))}
          </Select>
        </FormControl>
        <DateTimePicker
          label={t('开始')}
          value={from}
          onChange={(v) => {
            if (v) setFrom(v)
          }}
          slotProps={{ textField: { size: 'small' } }}
        />
        <DateTimePicker
          label={t('结束')}
          value={to}
          onChange={(v) => {
            if (v) setTo(v)
          }}
          slotProps={{ textField: { size: 'small' } }}
        />
        <Button variant="contained" onClick={load} disabled={deviceId === ''}>
          {t('查询')}
        </Button>
        <FormControlLabel
          control={<Switch checked={snap} onChange={(e) => { setSnap(e.target.checked) }} />}
          label={t('道路纠偏')}
        />
        <FormControlLabel
          control={<Switch size="small" checked={showCell} onChange={(e) => { setShowCell(e.target.checked) }} />}
          label={t('显示基站')}
        />
        <FormControlLabel
          control={<Switch size="small" checked={showWifi} onChange={(e) => { setShowWifi(e.target.checked) }} />}
          label={t('显示 WiFi')}
        />
        <Typography variant="body2" color="text.secondary">
          {points.length} {t('个轨迹点')}{stops.length > 0 ? ` · ${String(stops.length)} ${t('个停留点')}` : ''}{lbsOverlays.length > 0 ? ` · ${String(lbsOverlays.length)} ${t('个基站/WiFi点')}` : ''}{snap && snapped.isFetching ? ` · ${t('纠偏中…')}` : ''}
        </Typography>
        {stats && (
          <Typography variant="body2" color="text.secondary">
            {t('里程')} {stats.distKm.toFixed(2)} km · {t('时长')} {fmtDur(stats.durS)} · {t('最高')} {stats.maxSpd.toFixed(0)} · {t('均')} {stats.avgSpd.toFixed(0)} km/h
          </Typography>
        )}
        <ToggleButtonGroup size="small" exclusive value={speed} onChange={(_, v: number | null) => { if (v !== null) setSpeed(v) }}>
          {[0.5, 1, 2, 4, 8].map((sp) => (
            <ToggleButton key={sp} value={sp} sx={{ px: 1 }}>{sp}×</ToggleButton>
          ))}
        </ToggleButtonGroup>
        <Button size="small" disabled={points.length === 0} onClick={() => { doExport('csv') }}>{t('导出 CSV')}</Button>
        <Button size="small" disabled={points.length === 0} onClick={() => { doExport('gpx') }}>{t('导出 GPX')}</Button>
        <Button size="small" disabled={points.length === 0} onClick={() => { doExport('kml') }}>{t('导出 KML')}</Button>
      </Stack>

      <Box sx={{ flexGrow: 1, position: 'relative' }}>
        <MapView markers={[...headMarker, ...stops]} track={coords} overlays={lbsOverlays} />
        {head && (
          <Paper
            elevation={3}
            sx={{
              position: 'absolute', bottom: 10, left: 10, zIndex: 1,
              px: 1.5, py: 1, minWidth: 168, maxWidth: 220,
              bgcolor: 'background.paper', opacity: 0.94,
            }}
          >
            <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mb: 0.5 }}>
              {t('回放点')} {clampedIdx + 1} / {points.length}
            </Typography>
            <Box sx={{ display: 'grid', gridTemplateColumns: 'auto 1fr', columnGap: 1, rowGap: 0.25 }}>
              {headRows.map(([k, v]) => (
                <Box key={k} sx={{ display: 'contents' }}>
                  <Typography variant="caption" color="text.secondary">{k}</Typography>
                  <Typography variant="caption" sx={{ fontVariantNumeric: 'tabular-nums' }}>{v}</Typography>
                </Box>
              ))}
            </Box>
          </Paper>
        )}
      </Box>

      <Stack direction="row" spacing={2} sx={{ p: 2, alignItems: 'center' }}>
        <IconButton
          color="primary"
          disabled={points.length === 0}
          onClick={() => {
            setPlaying((p) => !p)
          }}
        >
          {playing ? <PauseIcon /> : <PlayArrowIcon />}
        </IconButton>
        <Slider
          min={0}
          max={Math.max(points.length - 1, 0)}
          value={clampedIdx}
          onChange={(_, v: number | number[]) => {
            setIdx(Array.isArray(v) ? (v[0] ?? 0) : v)
          }}
          disabled={points.length === 0}
        />
        <Typography variant="body2" sx={{ minWidth: 160 }}>
          {head ? dayjs.unix(head.ts).format('MM-DD HH:mm:ss') : '--'}
        </Typography>
      </Stack>
    </Box>
  )
}
