import ChevronLeftIcon from '@mui/icons-material/ChevronLeft'
import ChevronRightIcon from '@mui/icons-material/ChevronRight'
import CloseIcon from '@mui/icons-material/Close'
import ExpandLessIcon from '@mui/icons-material/ExpandLess'
import ExpandMoreIcon from '@mui/icons-material/ExpandMore'
import ListIcon from '@mui/icons-material/FormatListBulleted'
import MyLocationIcon from '@mui/icons-material/MyLocation'
import NavigationIcon from '@mui/icons-material/Navigation'
import VisibilityIcon from '@mui/icons-material/Visibility'
import VisibilityOffIcon from '@mui/icons-material/VisibilityOff'
import {
  Box,
  Button,
  Chip,
  CircularProgress,
  Dialog,
  DialogContent,
  DialogTitle,
  Divider,
  Drawer,
  Fab,
  IconButton,
  List,
  ListItem,
  ListItemButton,
  ListItemText,
  Paper,
  Stack,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from '@mui/material'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import dayjs from 'dayjs'
import { Fragment, useEffect, useMemo, useState } from 'react'
import { api } from '../api/client'
import type { Command, LbsLookup, NearbyDevice } from '../api/types'
import MapView, { type MapMarker, type MapOverlay } from '../components/MapView'
import ErrorAlert from '../components/ErrorAlert'
import ShareDialog from '../components/ShareDialog'
import { useConfirm } from '../components/ConfirmProvider'
import { amapNavLink } from '../lib/amap'
import { buildDeviceColorMap } from '../lib/deviceColor'
import { gpsRingRadius, srcColor, srcLabel } from '../lib/sources'
import { useT } from '../lib/i18n'
import { useLive } from '../store/live'
import { useLiveControl } from '../store/livectl'

const FIX_LABEL: Record<string, string> = {
  none: '无定位', '2d': '2D 卫星', '3d': '3D 卫星', lbs: '基站/WiFi',
}

// 电源运行档位标签与徽章配色（对应固件 loc_pm 的 P0-P3）。
const POWER_LABEL: Record<number, string> = { 0: '追踪', 1: '在线待机', 2: '长待机', 3: '关机' }
const POWER_COLOR: Record<number, 'success' | 'info' | 'warning' | 'default'> = {
  0: 'success', 1: 'info', 2: 'warning', 3: 'default',
}

// Default map-overlay visibility per source: GPS accuracy ring shown; 基站/WiFi
// circles hidden until explicitly enabled (they are large and may be stale).
const DEFAULT_SRC_VISIBLE: Record<string, boolean> = { gps: true, cell: false, wifi: false }

// Device-list status filter. Counts are derived from the same map-visible device set
// the list uses, so a chip's count always equals what selecting it shows.
type StatusFilter = 'all' | 'online' | 'offline' | 'low' | 'alert'
const LOW_BATTERY_PCT = 20 // mirrors the server LOW_BATTERY_PCT default
const STATUS_FILTERS: { key: StatusFilter; label: string; color: 'primary' | 'success' | 'default' | 'warning' | 'error' }[] = [
  { key: 'all', label: '全部', color: 'primary' },
  { key: 'online', label: '在线', color: 'success' },
  { key: 'offline', label: '离线', color: 'default' },
  { key: 'low', label: '低电', color: 'warning' },
  { key: 'alert', label: '告警', color: 'error' },
]

// fmtHMS formats a non-negative duration in seconds as HH:MM:SS.
function fmtHMS(sec: number): string {
  const s = Math.max(0, Math.floor(sec))
  const pad = (n: number) => String(n).padStart(2, '0')
  return `${pad(Math.floor(s / 3600))}:${pad(Math.floor((s % 3600) / 60))}:${pad(s % 60)}`
}

// agoText renders how long ago an ISO/epoch instant was, in Chinese-key form.
function agoText(atMs: number | null, nowMs: number, t: (s: string) => string): string {
  if (atMs === null || nowMs === 0) return '—'
  const sec = Math.floor((nowMs - atMs) / 1000)
  if (sec < 0) return '—'
  if (sec < 60) return `${String(sec)} ${t('秒前')}`
  const min = Math.floor(sec / 60)
  if (min < 60) return `${String(min)} ${t('分钟前')}`
  return `${String(Math.floor(min / 60))} ${t('小时前')}`
}

function fmt(v: number | null | undefined, digits = 0, unit = ''): string {
  return typeof v === 'number' && Number.isFinite(v) ? `${v.toFixed(digits)}${unit}` : '—'
}

// fmtUptime renders seconds-since-boot as a compact 已开机 duration.
export function fmtUptime(sec: number | null | undefined): string {
  if (typeof sec !== 'number' || !Number.isFinite(sec) || sec < 0) return '—'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d > 0) return `${String(d)}天${String(h)}时${String(m)}分`
  if (h > 0) return `${String(h)}时${String(m)}分`
  return `${String(m)}分`
}

function numOr(v: unknown): number {
  return typeof v === 'number' && Number.isFinite(v) ? v : 0
}
// readCon reads one GNSS constellation {v: visible, t: tracked} from a gpsdiag ack.
function readCon(p: Record<string, unknown>, k: string): { v: number; t: number } {
  const r = p[k]
  if (r !== null && typeof r === 'object') {
    const o = r as Record<string, unknown>
    return { v: numOr(o.v), t: numOr(o.t) }
  }
  return { v: 0, t: 0 }
}
const CONSTELLATIONS: [string, string][] = [
  ['GPS', 'gps'], ['北斗', 'bds'], ['GLONASS', 'glo'], ['QZSS', 'qzss'],
]

// DeviceInfoCard is the realtime info bubble shown when a device marker is selected.
function DeviceInfoCard(props: {
  sn: string
  uuid: string | null
  name: string
  onClose: () => void
  onLocate: (src: 'cell' | 'wifi') => void
  positions: LbsLookup[] // latest 基站/WiFi fix per source (overlay layers)
  visible: Record<string, boolean> // which sources' circles are drawn on the map
  onToggleSource: (id: string) => void // show/hide a source's circle
  lbsLoading: boolean
  lbsError: unknown
  wifiScanning: boolean // a WiFi locate is downlinked and its result not yet in
  onRetryLocate: () => void
  onStartTrack: () => void
  onStopTrack: () => void
  trackPending: boolean
  onShare: () => void
}) {
  const { sn, uuid, name, onClose, onLocate, positions, visible, onToggleSource, lbsLoading, lbsError, wifiScanning, onRetryLocate } = props
  const { onStartTrack, onStopTrack, trackPending, onShare } = props
  const t = useT()
  // 手机屏幕上卡片会遮住大半地图，默认折叠成标题条；PC 默认展开。
  // noSsr：保证首次渲染就返回真实匹配值（useState 初值只取一次）。
  const isMobile = useMediaQuery(useTheme().breakpoints.down('md'), { noSsr: true })
  const [collapsed, setCollapsed] = useState(isMobile)
  // 隐私：经纬度/地址默认隐藏，点小眼睛显示；用 localStorage 记住上次选择(跨设备卡片共用)。
  const [hidePos, setHidePos] = useState(() => {
    try { return localStorage.getItem('loc_hide_pos') !== '0' } catch { return true }
  })
  const toggleHidePos = () => {
    setHidePos((h) => {
      const next = !h
      try { localStorage.setItem('loc_hide_pos', next ? '1' : '0') } catch { /* ignore */ }
      return next
    })
  }
  const live = useLive((s) => s.positions[sn])
  const snapQ = useQuery({
    queryKey: ['snapshot', uuid],
    queryFn: () => api.getSnapshot(uuid ?? ''),
    enabled: uuid !== null,
    refetchInterval: 4000,
  })
  const snap = snapQ.data
  const qc = useQueryClient()
  const confirm = useConfirm()

  // 乐观意图：点休眠/唤醒后设备遥测(pm)要下一个上报周期才更新，故本地先按意图立即反映(≤3min)，
  // 待设备实际状态确认后自动清除；超时也回落到实测值。避免"点了没反应/状态滞后"的困惑。
  const [pmIntent, setPmIntent] = useState<{ want: 'sleep' | 'wake'; at: number } | null>(null)
  // 已下发的省电命令：记录 command_id 以轮询设备 ack 状态，显示"✓设备已确认 / ✗失败/超时"。
  const [pmCmd, setPmCmd] = useState<{ id: number; kind: 'sleep' | 'wake' } | null>(null)

  // 省电快捷控制：下发 sleep(P1)/wake。API 返回=服务器已受理并下发到 broker；设备执行是异步的，
  // 故记录 command_id、随后轮询其 ack 状态给出"设备侧已确认"的强反馈。
  const power = useMutation({
    mutationFn: (body: { cmd: string; mode?: number }) => api.sendCommand(uuid ?? '', body),
    onSuccess: (data, body) => {
      void qc.invalidateQueries({ queryKey: ['snapshot', uuid] })
      setPmCmd({ id: data.command_id, kind: body.cmd === 'wake' ? 'wake' : 'sleep' })
    },
  })
  // 轮询该命令直到设备 ack(acked)/失败/超时；到终态即停止轮询。
  const pmCmdQ = useQuery({
    queryKey: ['pm-cmd', uuid, pmCmd?.id],
    queryFn: () => api.listCommands(uuid ?? ''),
    enabled: pmCmd !== null && uuid !== null,
    refetchInterval: (q) => {
      const c = (q.state.data ?? []).find((x) => x.id === pmCmd?.id)
      return c && c.status !== 'sent' ? false : 2500
    },
  })
  const pmCmdStatus: Command['status'] | null = pmCmd
    ? ((pmCmdQ.data ?? []).find((c) => c.id === pmCmd.id)?.status ?? 'sent')
    : null

  // ticking clock (kept out of render purity): 1s so the "距离上次通讯" HH:MM:SS counts
  // up live (also keeps the tracking countdown + "N秒前" ages fresh).
  const [now, setNow] = useState(0)
  useEffect(() => {
    const tick = () => { setNow(Date.now()) }
    const t0 = window.setTimeout(tick, 0)
    const iv = window.setInterval(tick, 1000)
    return () => { window.clearTimeout(t0); window.clearInterval(iv) }
  }, [])
  const trackUntilMs = snap?.track_until != null ? snap.track_until * 1000 : 0
  const tracking = now > 0 && trackUntilMs > now
  const remainMin = Math.max(0, Math.round((trackUntilMs - now) / 60000))

  // GPS values from live feed (instant) or snapshot (polled)
  const lat = live?.lat ?? snap?.lat
  const lon = live?.lon ?? snap?.lon
  const spd = live?.spd ?? snap?.spd
  const cog = live?.cog ?? snap?.cog
  const alt = live?.alt ?? snap?.alt
  const fix = live?.fix ?? snap?.fix
  const ts = live?.ts ?? snap?.ts
  const online = live?.online ?? snap?.online ?? false
  const rsrp = snap?.rsrp
  const sat = snap?.sat
  const battery = snap?.battery

  // 定位 shows the CURRENT GNSS state (device reports gfix on every telemetry cycle),
  // e.g. 无定位 when the fix is lost — not a lingering old "3D". Position age lives in
  // the freshness banner + per-source list below, so no stale-minute suffix here.
  const fixCell = fix ? t(FIX_LABEL[fix] ?? fix) : '—'

  // Data freshness: the position/telemetry shown is the LAST reported fix. Distinguish
  // "live now" from "last known" so an online-but-no-GPS (or offline) device doesn't
  // look like its stale coordinates are current.
  const dataAgeSec = now > 0 && ts != null ? Math.floor(now / 1000 - ts) : null
  const dataLive = online && dataAgeSec !== null && dataAgeSec < 120
  // Time since the device last contacted the server (ANY message, incl. telemetry
  // heartbeats) — a true liveness clock, distinct from 更新 (last GNSS fix).
  const commAgeSec = now > 0 && snap?.last_seen != null ? Math.floor(now / 1000 - snap.last_seen) : null

  // 电源状态：运行档位(power_mode) + 休眠时的"距下次唤醒"倒计时(next_wake - now)。
  const powerMode = snap?.power_mode
  const observedSleeping = powerMode === 1 || powerMode === 2
  // 乐观：意图未过期(≤3min)内按意图显示，之后回落到实测(pm)。意图无需主动清除——
  // 到期自然失效、再次点击会被覆盖；若设备最终没按意图变化，到期后如实回落实测状态。
  const intentActive = pmIntent != null && now > 0 && now - pmIntent.at < 180000
  const sleeping = intentActive ? pmIntent.want === 'sleep' : observedSleeping
  const wakeInSec = sleeping && snap?.next_wake != null && now > 0 ? snap.next_wake - now / 1000 : null

  // 字段分类：
  //  runtime   = 设备运行时状态(速度/信号/开机/定位/电源/距唤醒)——离线设备不可能有，离线时隐藏；
  //  lastknown = 最后一次的定位/遥测(经纬度/海拔/航向/更新)——离线时保留但灰显，标明是旧数据；
  //  static    = 设备身份(ICCID)——始终正常显示。
  //  sensitive = 经纬度，受隐私开关控制(隐藏时打码)。
  interface InfoRow { k: string; v: string; kind: 'runtime' | 'lastknown' | 'static'; sensitive?: boolean }
  const allRows: InfoRow[] = [
    { k: t('纬度'), v: lat != null ? lat.toFixed(6) : '—', kind: 'lastknown', sensitive: true },
    { k: t('经度'), v: lon != null ? lon.toFixed(6) : '—', kind: 'lastknown', sensitive: true },
    { k: t('速度'), v: spd != null ? fmt(spd, 1, ' km/h') : '—', kind: 'runtime' },
    { k: t('海拔'), v: alt != null ? fmt(alt, 1, ' m') : '—', kind: 'lastknown' },
    { k: t('航向'), v: cog != null ? fmt(cog, 0, '°') : '—', kind: 'lastknown' },
    { k: t('信号'), v: rsrp ? `${String(rsrp)} dBm` : '—', kind: 'runtime' },
    { k: t('电量'), v: battery != null ? `${String(battery)}%` : '—', kind: 'lastknown' },
    { k: t('开机'), v: fmtUptime(snap?.uptime), kind: 'runtime' },
    { k: t('定位'), v: fixCell, kind: 'runtime' },
    { k: t('更新'), v: ts ? dayjs.unix(ts).format('HH:mm:ss') : '—', kind: 'lastknown' },
    { k: t('电源'), v: powerMode != null ? t(POWER_LABEL[powerMode] ?? '未知') : '—', kind: 'runtime' },
    ...(wakeInSec != null ? [{ k: t('距唤醒'), v: fmtHMS(wakeInSec), kind: 'runtime' } as InfoRow] : []),
    { k: 'ICCID', v: snap?.iccid ?? '—', kind: 'static' },
  ]
  // 离线时保留所有行,只是 runtime 字段(设备运行时状态)对离线设备无意义 → 值显示为 —(占位),
  // 行不隐藏,保持布局稳定;last-known 字段仍显最后一次的值(灰显)。
  const rows = allRows
  const maskPos = (v: string) => (hidePos ? '••••••' : v)

  // satellite type/count detail (gpsdiag): polled on demand to avoid spamming the device.
  // 休眠时绝不轮询(gpsdiag 是命令下行)，否则会不停把设备吵醒、永远睡不着。
  const [showSat, setShowSat] = useState(false)
  useEffect(() => {
    if (!showSat || uuid === null || sleeping) return
    const fire = () => { void api.sendCommand(uuid, { cmd: 'gpsdiag' }) }
    fire()
    const timer = window.setInterval(fire, 30000)
    return () => { window.clearInterval(timer) }
  }, [showSat, uuid, sleeping])
  const cmdsQ = useQuery({
    queryKey: ['commands', uuid],
    queryFn: () => api.listCommands(uuid ?? ''),
    enabled: showSat && uuid !== null,
    refetchInterval: 5000,
  })
  const diag = useMemo(() => {
    const g = (cmdsQ.data ?? []).find((c) => c.cmd === 'gpsdiag' && c.ack_payload)
    return g?.ack_payload
  }, [cmdsQ.data])

  // Independent positioning sources shown together: GPS (from the live/snapshot fix,
  // with an HDOP-derived accuracy) plus each 基站/WiFi fix from /positions — every one
  // at its own centre + radius, so they never overwrite each other.
  const sources = useMemo(() => {
    const out: { id: string; name: string; color: string; lat: number | null; lon: number | null; radius: number | null; ago: string; nofix?: boolean }[] = []
    // GPS 始终显示(与基站/WiFi 一致)：有 fix 时给实时坐标+精度圈可在地图切换；
    // 无 fix 时保留一行显示"无定位"，不再整行消失。
    const hasGps = (fix === '2d' || fix === '3d') && lat != null && lon != null
    out.push({
      id: 'gps', name: srcLabel('gps'), color: srcColor('gps'),
      lat: hasGps ? lat : null, lon: hasGps ? lon : null,
      radius: hasGps ? gpsRingRadius(snap?.hdop) : null,
      ago: agoText(ts != null ? ts * 1000 : null, now, t), nofix: !hasGps,
    })
    // 基站/WiFi：始终各显示一行——有最新定位则给坐标+精度圈可在地图切换；无数据也保留一行
    // 用"无定位/—"占位，不再整行消失(与 GPS 一致)。
    for (const src of ['cell', 'wifi'] as const) {
      const p = positions.find((x) => x.src === src && x.lat != null && x.lon != null)
      out.push({
        id: src, name: srcLabel(src), color: srcColor(src),
        lat: p?.lat ?? null, lon: p?.lon ?? null,
        radius: p != null ? (p.radius ?? 0) : null,
        ago: p != null ? agoText(Date.parse(p.created_at), now, t) : '—', nofix: p == null,
      })
    }
    return out
  }, [fix, lat, lon, snap?.hdop, ts, positions, now, t])

  return (
    <Paper
      elevation={4}
      sx={{ position: 'absolute', top: 58, left: 10, width: 200, maxWidth: '60vw', zIndex: 2, p: 0.75 }}
    >
      <Stack direction="row" spacing={0.5} sx={{ alignItems: 'center', mb: 0.5 }}>
        <Typography variant="caption" sx={{ flexGrow: 1, fontWeight: 600, lineHeight: 1.2 }} noWrap>
          {name}
        </Typography>
        <Chip size="small" label={online ? t('在线') : t('离线')} color={online ? 'success' : 'default'} sx={{ height: 18, '& .MuiChip-label': { px: 0.75, fontSize: 10 } }} />
        {powerMode != null && powerMode !== 0 && (
          <Chip size="small" label={t(POWER_LABEL[powerMode] ?? '省电')} color={POWER_COLOR[powerMode] ?? 'default'} sx={{ height: 18, '& .MuiChip-label': { px: 0.75, fontSize: 10 } }} />
        )}
        <IconButton size="small" sx={{ p: 0.25 }} onClick={toggleHidePos} aria-label={hidePos ? 'show-position' : 'hide-position'} title={hidePos ? t('显示经纬度/位置') : t('隐藏经纬度/位置')}>
          {hidePos ? <VisibilityOffIcon sx={{ fontSize: 16 }} /> : <VisibilityIcon sx={{ fontSize: 16 }} />}
        </IconButton>
        <IconButton size="small" sx={{ p: 0.25 }} onClick={() => { setCollapsed((c) => !c) }} aria-label={collapsed ? 'expand' : 'collapse'}>
          {collapsed ? <ExpandMoreIcon sx={{ fontSize: 16 }} /> : <ExpandLessIcon sx={{ fontSize: 16 }} />}
        </IconButton>
        <IconButton size="small" sx={{ p: 0.25 }} onClick={onClose} aria-label="close">
          <CloseIcon sx={{ fontSize: 16 }} />
        </IconButton>
      </Stack>

      {dataAgeSec !== null && (
        <Typography
          variant="caption"
          sx={{ display: 'block', mb: collapsed ? 0 : 0.5, fontSize: 10.5, fontWeight: 600, color: dataLive ? 'success.main' : online ? 'warning.main' : 'text.secondary' }}
        >
          {dataLive
            ? `● ${t('实时数据')}`
            : `⚠ ${online ? t('在线 · 位置为最后一次') : t('离线 · 数据为最后一次')} · ${agoText(ts != null ? ts * 1000 : null, now, t)}`}
        </Typography>
      )}

      {!collapsed && <>
      {commAgeSec !== null && (
        <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mb: 0.5, fontSize: 10.5, fontVariantNumeric: 'tabular-nums' }}>
          {t('距离上次通讯')} {fmtHMS(commAgeSec)}
        </Typography>
      )}

      <Box sx={{ display: 'grid', gridTemplateColumns: 'auto 1fr', columnGap: 0.75, rowGap: 0.2 }}>
        {rows.map((r) => {
          // 离线时:runtime 字段(设备运行时状态)无意义 → 显示 —;last-known 字段保留最后一次的值。
          // 两者都灰显以区分"非实时";sensitive 行(经纬度)按隐私开关打码。
          const offlineRuntime = !online && r.kind === 'runtime'
          const dim = !online && (r.kind === 'runtime' || r.kind === 'lastknown')
          const raw = offlineRuntime ? '—' : r.v
          const val = r.sensitive ? maskPos(raw) : raw
          return (
            <Fragment key={r.k}>
              <Typography variant="caption" sx={{ fontSize: 10.5, color: dim ? 'text.disabled' : 'text.secondary' }}>{r.k}</Typography>
              <Typography variant="caption" sx={{ fontSize: 11, fontVariantNumeric: 'tabular-nums', color: dim ? 'text.disabled' : 'text.primary' }}>{val}</Typography>
            </Fragment>
          )
        })}
      </Box>
      {snap?.address != null && snap.address !== '' && (
        <Typography variant="caption" sx={{ display: 'block', mt: 0.5, fontSize: 10.5, color: !online ? 'text.disabled' : 'text.secondary' }}>
          📍 {maskPos(snap.address)}
        </Typography>
      )}

      <Divider sx={{ my: 0.75 }} />
      {sleeping && (
        <Typography variant="caption" sx={{ display: 'block', mb: 0.5, fontSize: 10.5, color: 'warning.main' }}>
          {t('休眠中 · 除"唤醒"外操作已禁用')}
        </Typography>
      )}
      <Stack direction="row" spacing={0.5} sx={{ alignItems: 'center' }}>
        <Button size="small" variant="outlined" disabled={lbsLoading || sleeping} onClick={() => { onLocate('cell') }} sx={{ flex: 1, py: 0.25, fontSize: 11, minWidth: 0 }}>
          {t('基站定位')}
        </Button>
        <Button size="small" variant="outlined" disabled={lbsLoading || sleeping} onClick={() => { onLocate('wifi') }} sx={{ flex: 1, py: 0.25, fontSize: 11, minWidth: 0 }}>
          {t('WiFi 定位')}
        </Button>
        {lbsLoading && <CircularProgress size={14} />}
      </Stack>
      {wifiScanning && (
        <Stack direction="row" spacing={0.5} sx={{ alignItems: 'center', mt: 0.5 }}>
          <CircularProgress size={12} />
          <Typography variant="caption" color="text.secondary" sx={{ fontSize: 11 }}>
            {t('WiFi 扫描中…（设备关闭射频扫描后重连，约需数十秒）')}
          </Typography>
        </Stack>
      )}
      {!!lbsError && <ErrorAlert error={lbsError} onRetry={onRetryLocate} sx={{ mt: 0.5, py: 0, fontSize: 11 }} />}
      {sources.length > 0 && (
        <>
          <Stack spacing={0.25} sx={{ mt: 0.5 }}>
            {sources.map((s) => {
              const hasCoord = s.lat != null && s.lon != null   // 无定位(GPS无fix)时不可切换、不显坐标
              const on = hasCoord && (visible[s.id] ?? false)
              return (
                <Box
                  key={s.id}
                  onClick={hasCoord ? () => { onToggleSource(s.id) } : undefined}
                  sx={{ display: 'flex', alignItems: 'flex-start', gap: 0.5, cursor: hasCoord ? 'pointer' : 'default', opacity: hasCoord ? (on ? 1 : 0.5) : 0.65, userSelect: 'none' }}
                  title={hasCoord ? (on ? t('点击隐藏该定位圈') : t('点击在地图上显示该定位圈')) : ''}
                >
                  <Box sx={{ width: 9, height: 9, borderRadius: '50%', flexShrink: 0, mt: '3px', border: `2px solid ${s.color}`, bgcolor: on ? s.color : 'transparent' }} />
                  <Box sx={{ minWidth: 0, flex: 1 }}>
                    <Typography variant="caption" sx={{ fontSize: 11.5 }}>
                      {t(s.name)} · {s.radius != null ? `±${String(s.radius)} m` : t('无定位')} · {s.ago}
                    </Typography>
                    {s.lat != null && s.lon != null && (
                      <Typography variant="caption" color="text.secondary" sx={{ display: 'block', fontSize: 10.5, fontVariantNumeric: 'tabular-nums' }}>
                        {s.lat.toFixed(5)}, {s.lon.toFixed(5)}
                      </Typography>
                    )}
                  </Box>
                </Box>
              )
            })}
          </Stack>
          <Typography variant="caption" color="text.disabled" sx={{ display: 'block', mt: 0.25, fontSize: 10, lineHeight: 1.3 }}>
            {t('点击来源可在地图上显示/隐藏其定位圈')}
          </Typography>
        </>
      )}

      {tracking ? (
        <Stack direction="row" spacing={0.5} sx={{ alignItems: 'center', mt: 0.5 }}>
          <Chip
            size="small"
            color="info"
            label={`${t('高频追踪')} · ${t('剩')} ${String(remainMin)} ${t('分')}`}
            sx={{ flexGrow: 1, height: 20, '& .MuiChip-label': { px: 0.75, fontSize: 10 } }}
          />
          <Button size="small" onClick={onStopTrack} disabled={trackPending} sx={{ py: 0, fontSize: 10, minWidth: 0 }}>
            {t('停止')}
          </Button>
        </Stack>
      ) : (
        <Button size="small" fullWidth onClick={onStartTrack} disabled={trackPending || sleeping} sx={{ mt: 0.5, py: 0.25, fontSize: 11 }}>
          {t('高频追踪 10 分钟')}
        </Button>
      )}

      {/* 省电快捷控制：进入 P1 在线待机 / 唤醒回 P0 追踪（详细档位与定时策略在"设备→配置"里设）。
          均二次确认；下发后给文字反馈；点击即乐观切换状态(不必干等遥测)。 */}
      <Stack direction="row" spacing={0.5} sx={{ alignItems: 'center', mt: 0.5 }}>
        <Button
          size="small" variant="outlined" color="warning"
          disabled={power.isPending || uuid === null || sleeping}
          onClick={() => {
            void confirm({ title: t('进入休眠'), message: t('确定让该设备进入休眠(P1)？休眠期间除"唤醒"外操作会被禁用，状态灯会熄灭。'), confirmText: t('进入休眠'), danger: true })
              .then((ok) => { if (ok) { setPmCmd(null); setPmIntent({ want: 'sleep', at: Date.now() }); power.mutate({ cmd: 'sleep', mode: 1 }) } })
          }}
          sx={{ flex: 1, py: 0.25, fontSize: 11, minWidth: 0 }}
        >
          {t('进入休眠')}
        </Button>
        <Button
          size="small" variant="outlined"
          disabled={power.isPending || uuid === null || !sleeping}
          onClick={() => {
            void confirm({ title: t('唤醒设备'), message: t('确定唤醒该设备回追踪(P0)？设备若在深睡，最长可能需要一个汇报周期才响应。'), confirmText: t('唤醒') })
              .then((ok) => { if (ok) { setPmCmd(null); setPmIntent({ want: 'wake', at: Date.now() }); power.mutate({ cmd: 'wake' }) } })
          }}
          sx={{ flex: 1, py: 0.25, fontSize: 11, minWidth: 0 }}
        >
          {t('唤醒')}
        </Button>
        {power.isPending && <CircularProgress size={14} />}
      </Stack>
      {(power.isPending || power.isError || pmCmd) && (
        <Typography
          variant="caption"
          sx={{ display: 'block', mt: 0.5, fontSize: 10.5, lineHeight: 1.3 }}
          color={power.isError || pmCmdStatus === 'failed' || pmCmdStatus === 'timeout' ? 'error.main' : pmCmdStatus === 'acked' ? 'success.main' : 'info.main'}
        >
          {power.isPending
            ? t('下发中…')
            : power.isError
              ? t('指令下发失败，请重试')
              : pmCmdStatus === 'acked'
                ? `✓ ${t('设备已确认')}${pmCmd?.kind === 'wake' ? t('唤醒') : t('休眠')}`
                : pmCmdStatus === 'failed'
                  ? `✗ ${t('设备执行失败')}`
                  : pmCmdStatus === 'timeout'
                    ? `✗ ${t('设备超时未确认（可能仍在深睡；稍后重试，或用短信/来电/电源键唤醒）')}`
                    : `⏳ ${t('已下发')}${pmCmd?.kind === 'wake' ? t('唤醒') : t('休眠')}${t('，等待设备确认…')}`}
        </Typography>
      )}

      <Button size="small" fullWidth onClick={onShare} sx={{ mt: 0.5, py: 0.25, fontSize: 11 }}>
        {t('分享位置')}
      </Button>

      <Button
        size="small"
        fullWidth
        disabled={sleeping}
        onClick={() => { setShowSat((s) => !s) }}
        sx={{ mt: 0.5, py: 0.25, fontSize: 11 }}
      >
        {/* Only show the sat count when there IS a current fix — otherwise it's a stale
            number from the last fix and contradicts 无定位. */}
        {`${showSat ? t('收起卫星详情') : t('卫星详情')}${(fix === '2d' || fix === '3d') && sat != null ? `${t('（参与定位')}${String(sat)}${t('）')}` : ''}`}
      </Button>
      {showSat && (
        <Box sx={{ mt: 0.25 }}>
          {diag ? (
            <Box sx={{ display: 'grid', gridTemplateColumns: 'auto 1fr', columnGap: 0.75, rowGap: 0.25 }}>
              {CONSTELLATIONS.map(([label, key]) => {
                const c = readCon(diag, key)
                return (
                  <Fragment key={key}>
                    <Typography variant="caption" color="text.secondary" sx={{ fontSize: 11 }}>{t(label)}</Typography>
                    <Typography variant="caption" sx={{ fontSize: 11.5, fontVariantNumeric: 'tabular-nums' }}>
                      {t('有信号')} {c.t} / {t('可见')} {c.v}
                    </Typography>
                  </Fragment>
                )
              })}
            </Box>
          ) : (
            <Typography variant="caption" color="text.secondary" sx={{ fontSize: 11 }}>{t('获取中…（约 30s 刷新一次）')}</Typography>
          )}
          {diag && (
            <Typography variant="caption" color="text.disabled" sx={{ display: 'block', mt: 0.5, fontSize: 10, lineHeight: 1.3 }}>
              {t('可见 ≥ 有信号 ≥ 参与定位；仅参与定位的卫星用于解算，故上方计数大于“参与定位”。')}
            </Typography>
          )}
        </Box>
      )}
      </>}
    </Paper>
  )
}

// 实时地图页的统一设备条目：合并 REST /api/devices 全量(含从未上报定位的已注册设备)、
// /positions(有定位快照) 与实时推送。无坐标(lat/lon 为 null)的设备仍进列表、可选中、可操作，
// 只是不在地图上打点。
interface DeviceEntry {
  sn: string
  uuid: string | null
  label: string
  online: boolean
  lat: number | null
  lon: number | null
  cog?: number
  battery?: number
}

const PANEL_WIDTH = 248

export default function Dashboard() {
  const theme = useTheme()
  const t = useT()
  const qc = useQueryClient()
  const isMobile = useMediaQuery(theme.breakpoints.down('md'))
  const setBbox = useLiveControl((s) => s.setBbox)
  const [follow, setFollow] = useState(true)
  // Coarse ticking clock so live-fix freshness (see entries merge) is re-evaluated even
  // when no new fix arrives — lets a stale online flag age out. The first tick fires via
  // setTimeout(…,0) rather than synchronously in the effect body (avoids the cascading-
  // render lint) and starts a 20s interval; 20s granularity ≪ the 120s freshness window.
  const [now, setNow] = useState(0)
  useEffect(() => {
    const tick = () => { setNow(Date.now()) }
    const t0 = window.setTimeout(tick, 0)
    const iv = window.setInterval(tick, 20000)
    return () => { window.clearTimeout(t0); window.clearInterval(iv) }
  }, [])
  // Only bound the realtime stream to the map viewport while this page is open;
  // restore the full stream on leave so other views still receive live fixes.
  useEffect(() => () => { setBbox(null) }, [setBbox])
  const positions = useQuery({ queryKey: ['positions'], queryFn: () => api.positions(), refetchInterval: 30000 })
  // 全量已注册设备(含从未上报定位者)。首屏即用其 online/lastSeen/坐标直接渲染，避免"先离线再变在线"。
  const devices = useQuery({ queryKey: ['devices'], queryFn: () => api.listDevices(), refetchInterval: 30000 })
  const alerts = useQuery({ queryKey: ['alerts', 'open'], queryFn: () => api.listAlerts(200), refetchInterval: 30000 })
  const livePositions = useLive((s) => s.positions)
  const [selected, setSelected] = useState<string | null>(null)
  const [nearby, setNearby] = useState<NearbyDevice[] | null>(null)
  const [locating, setLocating] = useState(false)
  const [listOpen, setListOpen] = useState(false)
  const [panelOpen, setPanelOpen] = useState(true)
  const [shareOpen, setShareOpen] = useState(false)
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all')
  // Which positioning-source circles are drawn on the map. Opt-in: GPS accuracy ring
  // on by default; 基站/WiFi circles are OFF (they're large and can be stale) until the
  // user clicks a source row to show it, or triggers that source's locate.
  const [srcVisible, setSrcVisible] = useState<Record<string, boolean>>(DEFAULT_SRC_VISIBLE)

  // 合并数据源：全量注册设备(/devices) ∪ 定位快照(/positions) ∪ 实时推送(live)。后者覆盖前者
  // 以取更实时的坐标/在线；从未上报定位的设备 lat/lon 为 null(仍进列表、可选中、可操作)。
  const entries = useMemo<DeviceEntry[]>(() => {
    const m = new Map<string, DeviceEntry>()
    for (const d of devices.data ?? []) {
      m.set(d.sn, {
        sn: d.sn, uuid: d.id, label: d.name || d.sn, online: d.online,
        lat: d.lat ?? null, lon: d.lon ?? null, battery: d.last_battery,
      })
    }
    for (const p of positions.data ?? []) {
      const cur = m.get(p.sn)
      m.set(p.sn, {
        sn: p.sn, uuid: p.device_id, label: p.name || (cur?.label ?? p.sn),
        online: p.online, lat: p.lat, lon: p.lon, battery: p.battery ?? cur?.battery,
      })
    }
    for (const lp of Object.values(livePositions)) {
      const cur = m.get(lp.sn)
      // Live wins on coordinates always, but its `online` is only trusted while the fix
      // is fresh (<120s). Once stale we defer to REST (/devices,/positions) so a device
      // that went offline during a WS gap can't stay pinned 在线 by an old fix. A live-only
      // SN not in REST (deleted / out-of-scope) is dropped once its fix ages out, so it
      // stops lingering on the map.
      const fresh = now > 0 && lp.ts != null && now / 1000 - lp.ts < 120
      if (cur == null && !fresh) continue
      m.set(lp.sn, {
        sn: lp.sn, uuid: cur?.uuid ?? lp.dev, label: cur?.label ?? lp.sn,
        online: fresh ? lp.online : (cur?.online ?? lp.online),
        lat: lp.lat, lon: lp.lon, cog: lp.cog, battery: cur?.battery,
      })
    }
    return [...m.values()].sort((a, b) => a.label.localeCompare(b.label))
  }, [devices.data, positions.data, livePositions, now])

  // Stable per-device identity colour (marker dot + trajectory line). Keyed by SN so
  // it never changes with online/selection state; distinct for every device shown.
  const colorBySn = useMemo(() => buildDeviceColorMap(entries.map((e) => e.sn)), [entries])

  // Map markers = only entries with real coordinates; fix-less devices are list-only
  // (no map dot) but still selectable + operable via the list.
  const markers = useMemo<MapMarker[]>(() => {
    const out: MapMarker[] = []
    for (const e of entries) {
      if (e.lat == null || e.lon == null) continue // 无坐标(暂无位置)的设备只进列表，不在地图打点
      out.push({ sn: e.sn, lat: e.lat, lon: e.lon, label: e.label, online: e.online, cog: e.cog, color: colorBySn.get(e.sn) })
    }
    return out
  }, [entries, colorBySn])

  const openAlertUuids = useMemo(
    () => new Set((alerts.data ?? []).filter((a) => a.state === 'open').map((a) => a.device_id)),
    [alerts.data],
  )
  // Counts derived from the same entry set the list shows → chip count == filtered size.
  const statusCounts = useMemo<Record<StatusFilter, number>>(() => {
    const c: Record<StatusFilter, number> = { all: entries.length, online: 0, offline: 0, low: 0, alert: 0 }
    for (const e of entries) {
      if (e.online) c.online++
      else c.offline++
      if (e.battery != null && e.battery <= LOW_BATTERY_PCT) c.low++
      if (e.uuid != null && openAlertUuids.has(e.uuid)) c.alert++
    }
    return c
  }, [entries, openAlertUuids])
  const shownEntries = useMemo(
    () =>
      entries.filter((e) => {
        switch (statusFilter) {
          case 'online': return e.online
          case 'offline': return !e.online
          case 'low': return e.battery != null && e.battery <= LOW_BATTERY_PCT
          case 'alert': return e.uuid != null && openAlertUuids.has(e.uuid)
          case 'all': return true
        }
      }),
    [entries, statusFilter, openAlertUuids],
  )

  // live trail of the selected device (recent path), drawn without auto-fit
  const trails = useLive((s) => s.trails)
  const selectedTrail = selected !== null ? trails[selected] : undefined

  // selected device's applicable geofences (own + group + tenant-wide)
  const selectedUuid = useMemo(
    () => entries.find((e) => e.sn === selected)?.uuid ?? null,
    [entries, selected],
  )
  const deviceFences = useQuery({
    queryKey: ['geofences', 'device', selectedUuid],
    queryFn: () => api.geofencesForDevice(selectedUuid ?? ''),
    enabled: selectedUuid !== null,
  })

  // manual LBS positioning for the selected device's bubble (基站 / WiFi, on demand).
  // Each trigger forces a fresh scan on the device, waits for it to publish, then
  // resolves via AMap — so the result reflects the current location, not a cached one.
  // Single round-trip: the server issues a fresh scan (with a correlation id),
  // waits for the device's reply (cell), and resolves it — no client-side guess
  // about timing. WiFi returns pending; its late result arrives via the live stream.
  const [lastLocateSrc, setLastLocateSrc] = useState<'cell' | 'wifi'>('cell')
  const invalidatePositions = () => { void qc.invalidateQueries({ queryKey: ['device-positions', selectedUuid] }) }
  const locate = useMutation({
    mutationFn: (src: 'cell' | 'wifi') => {
      setLastLocateSrc(src)
      setSrcVisible((v) => ({ ...v, [src]: true })) // reveal the source you just located
      return api.locate(selectedUuid ?? '', src)
    },
    // A cell locate resolves synchronously; refresh the overlay so it shows at once.
    // WiFi returns 202 pending; its late result triggers a refresh via useRealtime.
    onSuccess: invalidatePositions,
  })
  const ld = locate.data

  // The selected device's latest 基站/WiFi fix per source — the independent overlay
  // layers. GPS stays the primary marker; these never overwrite it. Polled so a fix
  // resolved elsewhere still appears; useRealtime invalidates it on a live LBS result.
  const devicePositions = useQuery({
    queryKey: ['device-positions', selectedUuid],
    queryFn: () => api.listDevicePositions(selectedUuid ?? ''),
    enabled: selectedUuid !== null,
    refetchInterval: 20000,
  })
  // Shared-key snapshot (deduped with DeviceInfoCard) — supplies the GPS centre + HDOP
  // for the accuracy ring overlay.
  const selSnap = useQuery({
    queryKey: ['snapshot', selectedUuid],
    queryFn: () => api.getSnapshot(selectedUuid ?? ''),
    enabled: selectedUuid !== null,
    refetchInterval: 4000,
  })

  // WiFi progress: pending until a live LBS result tagged with our req lands.
  const lbsEvents = useLive((s) => s.lbsEvents)
  const wifiArrived = ld?.pending === true && selected !== null && lbsEvents[selected]?.req === ld.req
  const wifiScanning = ld?.pending === true && !wifiArrived

  // Build the map overlays: GPS accuracy ring (from live/snapshot) + one circle per
  // 基站/WiFi source (from /positions), each at its own centre — drawn simultaneously.
  const overlays = useMemo<MapOverlay[]>(() => {
    if (selected === null) return []
    const out: MapOverlay[] = []
    const live = livePositions[selected]
    const snap = selSnap.data
    const fix = live?.fix ?? snap?.fix
    const glat = live?.lat ?? snap?.lat
    const glon = live?.lon ?? snap?.lon
    if (srcVisible.gps && (fix === '2d' || fix === '3d') && glat != null && glon != null) {
      out.push({ id: 'gps', lat: glat, lon: glon, radiusM: gpsRingRadius(snap?.hdop), color: srcColor('gps'), label: srcLabel('gps') })
    }
    for (const p of devicePositions.data ?? []) {
      if (p.lat == null || p.lon == null || !srcVisible[p.src]) continue
      out.push({ id: p.src, lat: p.lat, lon: p.lon, radiusM: p.radius ?? 0, color: srcColor(p.src), label: srcLabel(p.src) })
    }
    return out
  }, [selected, livePositions, selSnap.data, devicePositions.data, srcVisible])

  // Temporary high-frequency tracking for the selected device (auto-reverts server-side).
  const refreshSnap = () => { void qc.invalidateQueries({ queryKey: ['snapshot', selectedUuid] }) }
  const trackStart = useMutation({ mutationFn: () => api.startTrackMode(selectedUuid ?? '', 10), onSuccess: refreshSnap })
  const trackStop = useMutation({ mutationFn: () => api.stopTrackMode(selectedUuid ?? ''), onSuccess: refreshSnap })
  const trackPending = trackStart.isPending || trackStop.isPending

  const findNearest = () => {
    setLocating(true)
    navigator.geolocation.getCurrentPosition(
      (pos) => {
        api
          .nearest(pos.coords.latitude, pos.coords.longitude, 50000)
          .then((res) => {
            setNearby(res)
          })
          .catch(() => {
            setNearby([])
          })
          .finally(() => {
            setLocating(false)
          })
      },
      () => {
        setLocating(false)
        setNearby([])
      },
    )
  }

  const select = (sn: string) => {
    setSelected(sn)
    locate.reset() // clear any previous device's LBS result/circle
    setSrcVisible(DEFAULT_SRC_VISIBLE) // new device starts GPS-only (hide 基站/WiFi)
    if (isMobile) setListOpen(false)
  }

  const panel = (
    <Box sx={{ width: isMobile ? PANEL_WIDTH : '100%', display: 'flex', flexDirection: 'column', height: '100%' }}>
      <Stack direction="row" spacing={1} sx={{ p: 2, alignItems: 'center' }}>
        <Typography variant="h6" sx={{ flexGrow: 1 }}>
          {t('设备')} ({shownEntries.length})
        </Typography>
        <Button size="small" startIcon={<MyLocationIcon />} onClick={findNearest} disabled={locating}>
          {t('找最近')}
        </Button>
        {!isMobile && (
          <Tooltip title={t('收起')}>
            <IconButton size="small" onClick={() => { setPanelOpen(false) }}>
              <ChevronLeftIcon />
            </IconButton>
          </Tooltip>
        )}
      </Stack>
      <Stack direction="row" sx={{ px: 2, pb: 1, flexWrap: 'wrap', gap: 0.5 }}>
        {STATUS_FILTERS.map((f) => {
          const active = statusFilter === f.key
          return (
            <Chip
              key={f.key}
              size="small"
              color={f.color}
              variant={active ? 'filled' : 'outlined'}
              label={`${t(f.label)} ${String(statusCounts[f.key])}`}
              onClick={() => { setStatusFilter(active && f.key !== 'all' ? 'all' : f.key) }}
              sx={{ cursor: 'pointer' }}
            />
          )
        })}
      </Stack>
      <List dense sx={{ overflow: 'auto', flexGrow: 1 }}>
        {shownEntries.length === 0 && (
          <Typography variant="body2" color="text.secondary" sx={{ px: 2, py: 1 }}>
            {t('无匹配设备')}
          </Typography>
        )}
        {shownEntries.map((e) => (
          <ListItemButton
            key={e.sn}
            selected={e.sn === selected}
            onClick={() => {
              select(e.sn)
            }}
            sx={{ py: 0.5 }}
          >
            {/* per-device identity colour dot — matches this device's map marker & track */}
            <span
              style={{
                display: 'inline-block',
                width: 10,
                height: 10,
                borderRadius: '50%',
                background: colorBySn.get(e.sn) ?? '#2a78d6',
                marginRight: 8,
                flex: '0 0 auto',
                opacity: e.online ? 1 : 0.5,
                boxShadow: '0 0 0 1px rgba(0,0,0,.15)',
              }}
            />
            <ListItemText
              primary={e.label}
              secondary={e.lat == null || e.lon == null ? `${e.sn} · ${t('暂无位置')}` : e.sn}
              slotProps={{
                primary: { variant: 'body2', noWrap: true },
                secondary: { variant: 'caption', sx: { fontSize: 11, color: 'text.disabled' } },
              }}
            />
            <Chip size="small" label={e.online ? t('在线') : t('离线')} color={e.online ? 'success' : 'default'} sx={{ ml: 0.5 }} />
          </ListItemButton>
        ))}
      </List>
    </Box>
  )

  return (
    <Box sx={{ display: 'flex', height: '100%', position: 'relative' }}>
      {!isMobile && panelOpen && (
        <Box sx={{ width: PANEL_WIDTH, borderRight: 1, borderColor: 'divider', flexShrink: 0 }}>{panel}</Box>
      )}

      <Box sx={{ flexGrow: 1, minWidth: 0, position: 'relative' }}>
        {!isMobile && !panelOpen && (
          <Tooltip title={t('展开设备列表')}>
            <IconButton
              size="small"
              onClick={() => { setPanelOpen(true) }}
              sx={{ position: 'absolute', top: '50%', left: 8, transform: 'translateY(-50%)', zIndex: 2, bgcolor: 'background.paper', boxShadow: 2, '&:hover': { bgcolor: 'background.paper' } }}
            >
              <ChevronRightIcon />
            </IconButton>
          </Tooltip>
        )}
        <MapView
          markers={markers}
          selected={selected}
          onSelect={select}
          geofences={selected ? deviceFences.data : undefined}
          track={selectedTrail}
          trackColor={selected !== null ? colorBySn.get(selected) : undefined}
          fitTrack={false}
          autoFit
          overlays={overlays}
          onViewport={setBbox}
          follow={follow}
        />
        {selected !== null && (
          <Chip
            size="small"
            color={follow ? 'primary' : 'default'}
            variant={follow ? 'filled' : 'outlined'}
            label={follow ? t('跟随中') : t('跟随')}
            onClick={() => { setFollow((f) => !f) }}
            sx={{ position: 'absolute', top: 10, right: 52, zIndex: 2, cursor: 'pointer', bgcolor: follow ? undefined : 'background.paper' }}
          />
        )}
        {selected !== null && (
          <DeviceInfoCard
            sn={selected}
            uuid={selectedUuid}
            name={entries.find((e) => e.sn === selected)?.label ?? selected}
            onClose={() => { setSelected(null); locate.reset() }}
            onLocate={(src) => { locate.mutate(src) }}
            positions={devicePositions.data ?? []}
            visible={srcVisible}
            onToggleSource={(id) => { setSrcVisible((v) => ({ ...v, [id]: !v[id] })) }}
            lbsLoading={locate.isPending}
            lbsError={locate.error}
            wifiScanning={wifiScanning}
            onRetryLocate={() => { locate.mutate(lastLocateSrc) }}
            onStartTrack={() => { trackStart.mutate() }}
            onStopTrack={() => { trackStop.mutate() }}
            trackPending={trackPending}
            onShare={() => { setShareOpen(true) }}
          />
        )}
        {shareOpen && selectedUuid !== null && (
          <ShareDialog
            deviceId={selectedUuid}
            name={entries.find((e) => e.sn === selected)?.label ?? selected ?? ''}
            onClose={() => { setShareOpen(false) }}
          />
        )}
      </Box>

      {isMobile && (
        <>
          <Fab
            color="primary"
            size="medium"
            sx={{ position: 'absolute', bottom: 24, left: 16 }}
            onClick={() => {
              setListOpen(true)
            }}
          >
            <ListIcon />
          </Fab>
          <Drawer
            anchor="left"
            open={listOpen}
            onClose={() => {
              setListOpen(false)
            }}
          >
            {panel}
          </Drawer>
        </>
      )}

      <Dialog
        open={nearby !== null}
        onClose={() => {
          setNearby(null)
        }}
        fullWidth
      >
        <DialogTitle>{t('附近设备')}</DialogTitle>
        <DialogContent>
          {nearby?.length === 0 && <Typography color="text.secondary">{t('附近没有设备')}</Typography>}
          <List>
            {(nearby ?? []).map((d) => (
              <ListItem
                key={d.device_id}
                secondaryAction={
                  <Button
                    size="small"
                    startIcon={<NavigationIcon />}
                    component="a"
                    href={amapNavLink(d.lat, d.lon, d.name || d.sn)}
                    target="_blank"
                    rel="noreferrer"
                  >
                    {t('导航')}
                  </Button>
                }
              >
                <ListItemText primary={d.name || d.sn} secondary={`${d.distance_m.toFixed(0)} m`} />
              </ListItem>
            ))}
          </List>
        </DialogContent>
      </Dialog>
    </Box>
  )
}
