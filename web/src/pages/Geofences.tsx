import DeleteIcon from '@mui/icons-material/Delete'
import {
  Alert,
  Box,
  Button,
  Chip,
  Divider,
  FormControl,
  FormControlLabel,
  IconButton,
  InputLabel,
  List,
  ListItem,
  ListItemText,
  MenuItem,
  Select,
  Slider,
  Stack,
  Switch,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useMediaQuery,
  useTheme,
} from '@mui/material'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useMemo, useState } from 'react'
import { api } from '../api/client'
import { useConfirm } from '../components/ConfirmProvider'
import MapView, { type DraftShape } from '../components/MapView'
import { useT } from '../lib/i18n'
import { useAuth } from '../store/auth'

type Kind = 'circle' | 'polygon'
type Target = 'tenant' | 'group' | 'device'

// arrangeRing orders vertices by angle around their centroid, so a polygon never
// self-intersects regardless of the click order (e.g. tapping the 4 rectangle
// corners in any order yields a clean quad instead of a bow-tie).
function arrangeRing(pts: [number, number][]): [number, number][] {
  if (pts.length < 3) return pts
  const cx = pts.reduce((s, p) => s + p[0], 0) / pts.length
  const cy = pts.reduce((s, p) => s + p[1], 0) / pts.length
  return [...pts].sort((a, b) => Math.atan2(a[1] - cy, a[0] - cx) - Math.atan2(b[1] - cy, b[0] - cx))
}

export default function Geofences() {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const t = useT()
  const theme = useTheme()
  const isMobile = useMediaQuery(theme.breakpoints.down('md'))
  const isSuper = useAuth((s) => s.user?.role) === 'superadmin'

  const fences = useQuery({ queryKey: ['geofences'], queryFn: () => api.listGeofences() })
  const devices = useQuery({ queryKey: ['devices'], queryFn: () => api.listDevices() })
  const groups = useQuery({ queryKey: ['groups'], queryFn: () => api.listGroups() })
  const tenants = useQuery({ queryKey: ['tenants'], queryFn: () => api.listTenants(), enabled: isSuper })

  const [kind, setKind] = useState<Kind>('circle')
  const [name, setName] = useState('')
  const [trigger, setTrigger] = useState('both')
  const [target, setTarget] = useState<Target>('device')
  const [deviceId, setDeviceId] = useState('')
  const [groupId, setGroupId] = useState('')
  const [tenantId, setTenantId] = useState('')
  const [radiusM, setRadiusM] = useState(200)
  const [center, setCenter] = useState<[number, number] | null>(null)
  const [poly, setPoly] = useState<[number, number][]>([])
  const [drawing, setDrawing] = useState(false)
  const [autoArrange, setAutoArrange] = useState(true) // convex auto-order; off = keep click order (concave)
  const [dwellS, setDwellS] = useState(0) // seconds inside before enter alert (0 = immediate)
  const [schedOn, setSchedOn] = useState(false)
  const [schedDays, setSchedDays] = useState<number[]>([1, 2, 3, 4, 5]) // 0=Sun..6=Sat
  const [schedStart, setSchedStart] = useState('08:00')
  const [schedEnd, setSchedEnd] = useState('18:00')
  const ringFor = (p: [number, number][]) => (autoArrange ? arrangeRing(p) : p)

  // existing fences applicable to the chosen target, echoed on the map for context
  const deviceFences = useQuery({
    queryKey: ['geofences', 'device', deviceId],
    queryFn: () => api.geofencesForDevice(deviceId),
    enabled: target === 'device' && deviceId !== '',
  })
  const shownFences = useMemo(() => {
    if (target === 'device' && deviceId !== '') return deviceFences.data ?? []
    if (target === 'group' && groupId !== '') return (fences.data ?? []).filter((f) => f.group_id === groupId)
    return fences.data ?? []
  }, [target, deviceId, groupId, deviceFences.data, fences.data])

  const draft: DraftShape | null =
    kind === 'circle'
      ? center
        ? { kind: 'circle', center, radius_m: radiusM }
        : null
      : poly.length >= 3
        ? { kind: 'polygon', polygon: ringFor(poly) }
        : null

  const reset = () => {
    setCenter(null)
    setPoly([])
    setName('')
    setDrawing(false)
  }

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['geofences'] })
  }

  // Surface create/toggle/delete failures — previously every geofence mutation error
  // was swallowed, so a rejected save/toggle/delete looked like a no-op.
  const [opErr, setOpErr] = useState<string | null>(null)
  const onErr = (e: Error) => { setOpErr(e.message) }

  const create = useMutation({
    mutationFn: () =>
      api.createGeofence({
        name,
        kind,
        trigger,
        dwell_s: dwellS > 0 ? dwellS : undefined,
        schedule: schedOn
          ? { tz: 'Asia/Shanghai', windows: [{ days: schedDays, start: schedStart, end: schedEnd }] }
          : null,
        ...(isSuper ? { tenant_id: tenantId } : {}),
        ...(target === 'device' ? { device_id: deviceId } : {}),
        ...(target === 'group' ? { group_id: groupId } : {}),
        ...(kind === 'circle' && center ? { center, radius_m: radiusM } : {}),
        ...(kind === 'polygon' ? { polygon: ringFor(poly) } : {}),
      }),
    onSuccess: () => {
      setOpErr(null)
      reset()
      invalidate()
    },
    onError: onErr,
  })

  const del = useMutation({ mutationFn: (id: string) => api.deleteGeofence(id), onSuccess: invalidate, onError: onErr })
  const toggle = useMutation({
    mutationFn: (v: { id: string; enabled: boolean }) => api.toggleGeofence(v.id, v.enabled),
    onSuccess: invalidate,
    onError: onErr,
  })

  const onMapClick = (ll: [number, number]) => {
    if (!drawing) return // only draw while in draw mode — avoids accidental clicks
    if (kind === 'circle') setCenter(ll)
    else setPoly((p) => [...p, ll])
  }

  const geomReady = kind === 'circle' ? center !== null : poly.length >= 3
  const targetReady =
    (!isSuper || tenantId !== '') &&
    (target === 'tenant' || (target === 'device' && deviceId !== '') || (target === 'group' && groupId !== ''))
  const canSave = name !== '' && geomReady && targetReady && !create.isPending

  const panel = (
    <Box sx={{ width: isMobile ? '100%' : 360, p: 2, overflow: 'auto', flexShrink: 0 }}>
      <Typography variant="h6" sx={{ mb: 2 }}>
        {t('电子围栏')}
      </Typography>

      <Stack spacing={2}>
        <ToggleButtonGroup
          exclusive
          size="small"
          value={kind}
          onChange={(_, v: string | null) => {
            if (v) {
              setKind(v as Kind)
              setCenter(null)
              setPoly([])
            }
          }}
        >
          <ToggleButton value="circle">{t('圆形')}</ToggleButton>
          <ToggleButton value="polygon">{t('多边形')}</ToggleButton>
        </ToggleButtonGroup>

        <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
          <Button
            variant={drawing ? 'contained' : 'outlined'}
            color={drawing ? 'warning' : 'primary'}
            size="small"
            onClick={() => { setDrawing((d) => !d) }}
          >
            {drawing ? t('绘制中（点此停止）') : t('开始绘制')}
          </Button>
          {kind === 'polygon' && (
            <Button size="small" disabled={poly.length === 0} onClick={() => { setPoly((p) => p.slice(0, -1)) }}>
              {t('撤销上一点')}
            </Button>
          )}
        </Stack>

        {kind === 'polygon' && (
          <FormControlLabel
            control={<Switch size="small" checked={autoArrange} onChange={(e) => { setAutoArrange(e.target.checked) }} />}
            label={t('自动整理顶点（凸形，顺序随意）')}
          />
        )}

        <Alert severity={drawing ? 'warning' : 'info'} icon={false} sx={{ py: 0.5 }}>
          {!drawing
            ? t('先点「开始绘制」再在地图上点选，可自由拖动地图不误触。')
            : kind === 'circle'
              ? center
                ? t('已选圆心，用下方滑块或输入框调半径。再次点击地图可改圆心。')
                : t('点击地图选择圆心。')
              : autoArrange
                ? `${t('点击地图添加顶点（已')} ${String(poly.length)} ${t('个，至少 3 个）。顺序随意，自动连成不交叉的凸区域。')}`
                : `${t('凹多边形模式：沿边界「依次」点顶点（已')} ${String(poly.length)} ${t('个，至少 3 个），按点击顺序连线。')}`}
        </Alert>

        <TextField label={t('名称')} size="small" value={name} onChange={(e) => { setName(e.target.value) }} />

        {kind === 'circle' && (
          <Box>
            <TextField
              label={t('半径（米）')}
              size="small"
              type="number"
              fullWidth
              value={radiusM}
              onChange={(e) => { setRadiusM(Math.max(1, Number(e.target.value))) }}
            />
            <Slider
              size="small"
              min={20}
              max={5000}
              step={10}
              value={radiusM}
              onChange={(_, v: number | number[]) => { setRadiusM(Array.isArray(v) ? (v[0] ?? radiusM) : v) }}
              sx={{ mt: 1 }}
            />
          </Box>
        )}

        <FormControl size="small">
          <InputLabel id="trig">{t('触发')}</InputLabel>
          <Select labelId="trig" label={t('触发')} value={trigger} onChange={(e) => { setTrigger(e.target.value) }}>
            <MenuItem value="both">{t('进入和离开')}</MenuItem>
            <MenuItem value="enter">{t('仅进入')}</MenuItem>
            <MenuItem value="exit">{t('仅离开（安全区）')}</MenuItem>
          </Select>
        </FormControl>

        {isSuper && (
          <FormControl size="small">
            <InputLabel id="ten">{t('租户')}</InputLabel>
            <Select labelId="ten" label={t('租户')} value={tenantId} onChange={(e) => { setTenantId(e.target.value) }}>
              {(tenants.data ?? []).map((tn) => (
                <MenuItem key={tn.id} value={tn.id}>{tn.name}</MenuItem>
              ))}
            </Select>
          </FormControl>
        )}

        <ToggleButtonGroup
          exclusive
          size="small"
          value={target}
          onChange={(_, v: string | null) => { if (v) setTarget(v as Target) }}
        >
          <ToggleButton value="device">{t('单个设备')}</ToggleButton>
          <ToggleButton value="group">{t('设备组')}</ToggleButton>
          <ToggleButton value="tenant">{t('全部设备')}</ToggleButton>
        </ToggleButtonGroup>

        {target === 'device' && (
          <FormControl size="small">
            <InputLabel id="dev">{t('设备')}</InputLabel>
            <Select labelId="dev" label={t('设备')} value={deviceId} onChange={(e) => { setDeviceId(e.target.value) }}>
              {(devices.data ?? []).map((d) => (
                <MenuItem key={d.id} value={d.id}>{d.name || d.sn}</MenuItem>
              ))}
            </Select>
          </FormControl>
        )}
        {target === 'group' && (
          <FormControl size="small">
            <InputLabel id="grp">{t('设备组')}</InputLabel>
            <Select labelId="grp" label={t('设备组')} value={groupId} onChange={(e) => { setGroupId(e.target.value) }}>
              {(groups.data ?? []).map((g) => (
                <MenuItem key={g.id} value={g.id}>{g.name}（{g.device_count}）</MenuItem>
              ))}
            </Select>
          </FormControl>
        )}

        <TextField
          label={t('停留触发（秒，0=立即）')}
          size="small"
          type="number"
          value={dwellS}
          onChange={(e) => { setDwellS(Math.max(0, Number(e.target.value))) }}
          helperText={t('进入后需持续停留该秒数才告警，过滤路过')}
        />

        <FormControlLabel
          control={<Switch size="small" checked={schedOn} onChange={(e) => { setSchedOn(e.target.checked) }} />}
          label={t('仅在时段内生效（定时布防）')}
        />
        {schedOn && (
          <Stack spacing={1}>
            <ToggleButtonGroup
              size="small"
              value={schedDays}
              onChange={(_, v: number[]) => { setSchedDays(v) }}
              sx={{ flexWrap: 'wrap' }}
            >
              {([['日', 0], ['一', 1], ['二', 2], ['三', 3], ['四', 4], ['五', 5], ['六', 6]] as [string, number][]).map(([lbl, d]) => (
                <ToggleButton key={d} value={d} sx={{ px: 1.2 }}>{lbl}</ToggleButton>
              ))}
            </ToggleButtonGroup>
            <Stack direction="row" spacing={1}>
              <TextField label={t('开始')} type="time" size="small" value={schedStart} sx={{ flex: 1 }}
                slotProps={{ inputLabel: { shrink: true } }}
                onChange={(e) => { setSchedStart(e.target.value) }} />
              <TextField label={t('结束')} type="time" size="small" value={schedEnd} sx={{ flex: 1 }}
                slotProps={{ inputLabel: { shrink: true } }}
                onChange={(e) => { setSchedEnd(e.target.value) }} />
            </Stack>
          </Stack>
        )}

        {opErr !== null && (
          <Alert severity="error" onClose={() => { setOpErr(null) }}>{opErr}</Alert>
        )}
        <Stack direction="row" spacing={1}>
          <Button variant="contained" disabled={!canSave} onClick={() => { create.mutate() }}>
            {t('保存围栏')}
          </Button>
          <Button onClick={reset}>{t('清除')}</Button>
        </Stack>

        <Divider />
        <Typography variant="subtitle2">{t('已有围栏')}（{fences.data?.length ?? 0}）</Typography>
        <List dense>
          {(fences.data ?? []).map((f) => (
            <ListItem
              key={f.id}
              secondaryAction={
                <Stack direction="row" sx={{ alignItems: 'center' }}>
                  <Switch
                    size="small"
                    checked={f.enabled}
                    onChange={(e) => { toggle.mutate({ id: f.id, enabled: e.target.checked }) }}
                  />
                  <IconButton
                    size="small"
                    color="error"
                    onClick={() => {
                      void confirm({
                        title: t('删除围栏'),
                        message: `${t('确定删除围栏')}「${f.name}」${t('吗')}？`,
                        confirmText: t('删除'),
                        danger: true,
                      }).then((ok) => { if (ok) del.mutate(f.id) })
                    }}
                  >
                    <DeleteIcon fontSize="small" />
                  </IconButton>
                </Stack>
              }
            >
              <ListItemText
                primary={f.name}
                secondary={
                  <>
                    <Chip size="small" label={f.kind === 'circle' ? t('圆形') : t('多边形')} sx={{ mr: 0.5 }} />
                    <Chip size="small" label={f.scope === 'device' ? t('设备') : f.scope === 'group' ? t('组') : t('全部')} />
                  </>
                }
              />
            </ListItem>
          ))}
        </List>
      </Stack>
    </Box>
  )

  const map = <MapView markers={[]} geofences={shownFences} draft={draft} onMapClick={onMapClick} />

  if (isMobile) {
    // map on top with a fixed height (always visible), controls scroll below
    return (
      <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
        <Box sx={{ height: '45vh', flexShrink: 0, borderBottom: 1, borderColor: 'divider' }}>{map}</Box>
        <Box sx={{ flexGrow: 1, minHeight: 0, overflow: 'auto' }}>{panel}</Box>
      </Box>
    )
  }
  return (
    <Box sx={{ display: 'flex', height: '100%' }}>
      {panel}
      <Box sx={{ flexGrow: 1, minWidth: 0 }}>{map}</Box>
    </Box>
  )
}
