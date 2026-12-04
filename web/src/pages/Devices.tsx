import DeleteIcon from '@mui/icons-material/Delete'
import EditIcon from '@mui/icons-material/Edit'
import FolderIcon from '@mui/icons-material/Folder'
import MapIcon from '@mui/icons-material/Map'
import RadarIcon from '@mui/icons-material/Radar'
import RestartAltIcon from '@mui/icons-material/RestartAlt'
import SettingsIcon from '@mui/icons-material/Settings'
import ShieldIcon from '@mui/icons-material/Shield'
import {
  Alert as MuiAlert,
  Badge,
  Box,
  Button,
  Checkbox,
  Chip,
  Collapse,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  FormControl,
  FormControlLabel,
  IconButton,
  InputLabel,
  List,
  ListItem,
  ListItemButton,
  ListItemText,
  MenuItem,
  Select,
  Snackbar,
  Stack,
  Switch,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material'
import { DataGrid, type GridColDef, type GridSortModel } from '@mui/x-data-grid'
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import dayjs from 'dayjs'
import { Fragment, useEffect, useMemo, useState } from 'react'
import { api } from '../api/client'
import { useConfirm } from '../components/ConfirmProvider'
import ErrorAlert from '../components/ErrorAlert'
import MapView, { type MapMarker } from '../components/MapView'
import type { Device, Discovered, Group, Locinfo } from '../api/types'
import { useT } from '../lib/i18n'
import { useAuth } from '../store/auth'
import { useLive } from '../store/live'

function fmtUptime(sec: number | null | undefined): string {
  if (typeof sec !== 'number' || !Number.isFinite(sec) || sec < 0) return '—'
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  if (d > 0) return `${String(d)}天${String(h)}时${String(m)}分`
  if (h > 0) return `${String(h)}时${String(m)}分`
  return `${String(m)}分`
}

const SCENARIOS = ['asset', 'elderly', 'child', 'other']

const orDash = (v?: string | null): string => (v != null && v !== '' ? v : '—')

interface TenantOpt {
  id: string
  name: string
}

export default function Devices() {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const t = useT()
  const role = useAuth((s) => s.user?.role)
  const isSuper = role === 'superadmin'
  const canWrite = role !== 'viewer'

  // server-side list: search (debounced) + online/group filters + paging + sorting
  const [qInput, setQInput] = useState('')
  const [q, setQ] = useState('')
  const [onlineFilter, setOnlineFilter] = useState<'all' | 'online' | 'offline'>('all')
  const [groupFilter, setGroupFilter] = useState('')
  const [paginationModel, setPaginationModel] = useState({ page: 0, pageSize: 25 })
  const [sortModel, setSortModel] = useState<GridSortModel>([])
  useEffect(() => {
    const t = window.setTimeout(() => {
      setQ(qInput)
      setPaginationModel((m) => ({ ...m, page: 0 }))
    }, 300)
    return () => { window.clearTimeout(t) }
  }, [qInput])
  const sortItem = sortModel[0]
  const devices = useQuery({
    queryKey: ['devices', { page: paginationModel.page, size: paginationModel.pageSize, sort: sortItem?.field, dir: sortItem?.sort, q, onlineFilter, groupFilter }],
    queryFn: () => api.devicesPage({
      q,
      online: onlineFilter === 'all' ? undefined : onlineFilter === 'online' ? 'true' : 'false',
      group: groupFilter !== '' ? groupFilter : undefined,
      sort: sortItem?.field,
      dir: sortItem?.sort ?? undefined,
      limit: paginationModel.pageSize,
      offset: paginationModel.page * paginationModel.pageSize,
    }),
    placeholderData: keepPreviousData,
    refetchInterval: 30000, // keep the 状态/最后定位 columns fresh without a manual reload
  })
  const tenants = useQuery({ queryKey: ['tenants'], queryFn: () => api.listTenants(), enabled: isSuper })
  const groups = useQuery({ queryKey: ['groups'], queryFn: () => api.listGroups() })

  const [createOpen, setCreateOpen] = useState(false)
  const [groupsOpen, setGroupsOpen] = useState(false)
  const [discoverOpen, setDiscoverOpen] = useState(false)
  const [editFor, setEditFor] = useState<Device | null>(null)
  const [configFor, setConfigFor] = useState<Device | null>(null)
  const [monitorFor, setMonitorFor] = useState<Device | null>(null)

  const discovered = useQuery({
    queryKey: ['discovered'],
    queryFn: () => api.listDiscovered(),
    enabled: isSuper,
    refetchInterval: 15000,
  })
  const discoveredCount = discovered.data?.length ?? 0

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['devices'] })
  }

  // Single-device grid mutations surface failures via the same Snackbar as batch ops —
  // previously delete/arm/reboot failures (e.g. reboot rejected while the device sleeps,
  // or a permission error) were completely silent.
  const fail = (e: Error) => { setBatchMsg({ msg: e.message, ok: false }) }
  const del = useMutation({ mutationFn: (id: string) => api.deleteDevice(id), onSuccess: invalidate, onError: fail })
  const toggleArm = useMutation({
    mutationFn: (d: Device) => (d.armed ? api.disarm(d.id) : api.arm(d.id)),
    onSuccess: invalidate,
    onError: fail,
  })
  const reboot = useMutation({
    mutationFn: (id: string) => api.sendCommand(id, { cmd: 'reboot' }),
    onSuccess: () => { setBatchMsg({ msg: t('重启命令已下发'), ok: true }) },
    onError: fail,
  })

  // --- multi-select + batch operations ---
  const [sel, setSel] = useState<Set<string>>(new Set())
  const [batchMsg, setBatchMsg] = useState<{ msg: string; ok: boolean } | null>(null)
  const rows = devices.data?.items ?? []
  const total = devices.data?.total ?? 0
  // Selection is scoped to the currently-visible page: batch actions only ever act on
  // rows on screen, so a stale selection from another page/filter can never be deleted
  // by accident.
  const selIds = rows.filter((d) => sel.has(d.id)).map((d) => d.id)
  const allSel = rows.length > 0 && rows.every((d) => sel.has(d.id))
  const someSel = rows.some((d) => sel.has(d.id))
  const toggleAll = () => { setSel(allSel ? new Set() : new Set(rows.map((d) => d.id))) }
  const toggleOne = (id: string) => {
    setSel((prev) => {
      const n = new Set(prev)
      if (n.has(id)) n.delete(id)
      else n.add(id)
      return n
    })
  }
  const batch = useMutation({
    mutationFn: (v: { action: string; ids: string[] }) => api.batchDevices(v.action, v.ids),
    onSuccess: (r) => {
      const ok = r.results.filter((x) => x.ok).length
      const fail = r.results.length - ok
      setSel(new Set())
      setBatchMsg({ msg: `${t('批量操作完成')}: ${t('成功')} ${String(ok)}${fail > 0 ? `${t('，失败')} ${String(fail)}` : ''}`, ok: fail === 0 })
      invalidate()
    },
    onError: (e: Error) => { setBatchMsg({ msg: e.message, ok: false }) },
  })
  const runBatch = (action: string, opts?: { title: string; message: string; confirmText: string; danger?: boolean }) => {
    const ids = selIds // only the visible-page selection
    if (ids.length === 0) return
    if (opts) {
      void confirm(opts).then((ok) => { if (ok) batch.mutate({ action, ids }) })
    } else {
      batch.mutate({ action, ids })
    }
  }
  const selCol: GridColDef<Device> = {
    field: '__sel',
    headerName: '',
    width: 46,
    sortable: false,
    filterable: false,
    renderHeader: () => (
      <Checkbox size="small" checked={allSel} indeterminate={!allSel && someSel} onChange={toggleAll} />
    ),
    renderCell: (p) => (
      <Checkbox size="small" checked={sel.has(p.row.id)} onChange={() => { toggleOne(p.row.id) }} />
    ),
  }

  const groupOpts: TenantOpt[] = (groups.data ?? []).map((g) => ({ id: g.id, name: g.name }))
  const tenantOpts: TenantOpt[] = (tenants.data ?? []).map((tn) => ({ id: tn.id, name: tn.name }))

  const columns: GridColDef<Device>[] = [
    { field: 'name', headerName: t('名称'), flex: 1, minWidth: 120, renderCell: (p) => p.row.name || p.row.sn },
    { field: 'sn', headerName: 'SN', width: 140 },
    { field: 'imei', headerName: 'IMEI', width: 140, renderCell: (p) => orDash(p.row.imei) },
    { field: 'iccid', headerName: 'ICCID', width: 180, renderCell: (p) => orDash(p.row.iccid) },
    { field: 'group_name', headerName: t('分组'), width: 110, renderCell: (p) => p.row.group_name ?? '—' },
    {
      field: 'online',
      headerName: t('状态'),
      width: 84,
      renderCell: (p) => (
        <Chip size="small" label={p.row.online ? t('在线') : t('离线')} color={p.row.online ? 'success' : 'default'} />
      ),
    },
    { field: 'scenario', headerName: t('场景'), width: 84 },
    {
      field: 'armed',
      headerName: t('布防'),
      width: 76,
      renderCell: (p) => (p.row.armed ? <Chip size="small" color="warning" label={t('布防')} /> : '—'),
    },
    {
      field: 'last_fix_ts',
      headerName: t('最后定位'),
      width: 140,
      renderCell: (p) => (p.row.last_fix_ts ? dayjs(p.row.last_fix_ts).format('MM-DD HH:mm') : '—'),
    },
    {
      field: 'actions',
      headerName: '操作',
      width: 250,
      sortable: false,
      renderCell: (p) => (
        <Stack direction="row">
          <Tooltip title={t('实时监控')}>
            <span>
              <IconButton size="small" color="primary" onClick={() => { setMonitorFor(p.row) }}>
                <MapIcon fontSize="small" />
              </IconButton>
            </span>
          </Tooltip>
          <Tooltip title={t('编辑')}>
            <span>
              <IconButton size="small" disabled={!canWrite} onClick={() => { setEditFor(p.row) }}>
                <EditIcon fontSize="small" />
              </IconButton>
            </span>
          </Tooltip>
          <Tooltip title={t('配置')}>
            <span>
              <IconButton size="small" disabled={!canWrite} onClick={() => { setConfigFor(p.row) }}>
                <SettingsIcon fontSize="small" />
              </IconButton>
            </span>
          </Tooltip>
          <Tooltip title={p.row.armed ? t('撤防') : t('布防')}>
            <span>
              <IconButton
                size="small"
                disabled={!canWrite}
                color={p.row.armed ? 'warning' : 'default'}
                onClick={() => { toggleArm.mutate(p.row) }}
              >
                <ShieldIcon fontSize="small" />
              </IconButton>
            </span>
          </Tooltip>
          <Tooltip title={t('重启设备')}>
            <span>
              <IconButton
                size="small"
                disabled={!canWrite}
                onClick={() => {
                  void confirm({
                    title: t('重启设备'),
                    message: `${t('确定向')}「${p.row.name || p.row.sn}」${t('下发重启命令吗？')}`,
                    confirmText: t('重启'),
                  }).then((ok) => { if (ok) reboot.mutate(p.row.id) })
                }}
              >
                <RestartAltIcon fontSize="small" />
              </IconButton>
            </span>
          </Tooltip>
          <Tooltip title={t('删除')}>
            <span>
              <IconButton
                size="small"
                disabled={!canWrite}
                color="error"
                onClick={() => {
                  void confirm({
                    title: t('删除设备'),
                    message: `${t('确定删除设备')}「${p.row.name || p.row.sn}」${t('吗？历史轨迹保留，设备从平台移除。')}`,
                    confirmText: t('删除'),
                    danger: true,
                  }).then((ok) => { if (ok) del.mutate(p.row.id) })
                }}
              >
                <DeleteIcon fontSize="small" />
              </IconButton>
            </span>
          </Tooltip>
        </Stack>
      ),
    },
  ]

  return (
    <Box sx={{ p: 2, height: '100%', display: 'flex', flexDirection: 'column' }}>
      <Stack direction="row" spacing={1} sx={{ mb: 2, alignItems: 'center' }}>
        <Typography variant="h6" sx={{ flexGrow: 1 }}>
          {t('设备管理')}
        </Typography>
        {isSuper && (
          <Button
            startIcon={
              <Badge badgeContent={discoveredCount} color="error">
                <RadarIcon />
              </Badge>
            }
            onClick={() => { setDiscoverOpen(true) }}
          >
            {t('发现设备')}
          </Button>
        )}
        <Button startIcon={<FolderIcon />} disabled={!canWrite} onClick={() => { setGroupsOpen(true) }}>
          {t('管理分组')}
        </Button>
        <Button variant="contained" disabled={!canWrite} onClick={() => { setCreateOpen(true) }}>
          {t('新增设备')}
        </Button>
      </Stack>
      <Stack direction="row" spacing={1} sx={{ mb: 1, flexWrap: 'wrap', alignItems: 'center' }}>
        <TextField size="small" placeholder={t('搜索 名称 / SN / IMEI / ICCID')} value={qInput}
          onChange={(e) => { setQInput(e.target.value) }} sx={{ minWidth: 220 }} />
        <FormControl size="small" sx={{ minWidth: 120 }}>
          <InputLabel id="of-label">{t('在线状态')}</InputLabel>
          <Select labelId="of-label" label={t('在线状态')} value={onlineFilter}
            onChange={(e) => {
              const v = e.target.value
              setOnlineFilter(v === 'online' ? 'online' : v === 'offline' ? 'offline' : 'all')
              setPaginationModel((m) => ({ ...m, page: 0 }))
            }}>
            <MenuItem value="all">{t('全部')}</MenuItem>
            <MenuItem value="online">{t('在线')}</MenuItem>
            <MenuItem value="offline">{t('离线')}</MenuItem>
          </Select>
        </FormControl>
        <FormControl size="small" sx={{ minWidth: 140 }}>
          <InputLabel id="gf-label">{t('分组')}</InputLabel>
          <Select labelId="gf-label" label={t('分组')} value={groupFilter}
            onChange={(e) => { setGroupFilter(e.target.value); setPaginationModel((m) => ({ ...m, page: 0 })) }}>
            <MenuItem value="">{t('全部分组')}</MenuItem>
            {(groups.data ?? []).map((g) => (<MenuItem key={g.id} value={g.id}>{g.name}</MenuItem>))}
          </Select>
        </FormControl>
      </Stack>
      {canWrite && selIds.length > 0 && (
        <Stack direction="row" spacing={1} sx={{ mb: 1, flexWrap: 'wrap', alignItems: 'center' }}>
          <Typography variant="body2" color="text.secondary">{t('已选')} {selIds.length}{t('台：')}</Typography>
          <Button size="small" variant="outlined" disabled={batch.isPending} onClick={() => { runBatch('locate') }}>{t('一键定位')}</Button>
          <Button size="small" variant="outlined" disabled={batch.isPending} onClick={() => { runBatch('arm') }}>{t('批量布防')}</Button>
          <Button size="small" variant="outlined" disabled={batch.isPending} onClick={() => { runBatch('disarm') }}>{t('批量撤防')}</Button>
          <Button size="small" variant="outlined" disabled={batch.isPending}
            onClick={() => { runBatch('reboot', { title: t('批量重启'), message: `${t('确定向选中的')} ${String(selIds.length)}${t('台设备下发重启？')}`, confirmText: t('重启') }) }}>{t('批量重启')}</Button>
          <Button size="small" variant="outlined" color="error" disabled={batch.isPending}
            onClick={() => { runBatch('delete', { title: t('批量删除'), message: `${t('确定删除选中的')} ${String(selIds.length)}${t('台设备？历史轨迹保留。')}`, confirmText: t('删除'), danger: true }) }}>{t('批量删除')}</Button>
          <Button size="small" onClick={() => { setSel(new Set()) }}>{t('清除选择')}</Button>
        </Stack>
      )}
      <Box sx={{ flexGrow: 1 }}>
        <DataGrid
          rows={rows}
          columns={canWrite ? [selCol, ...columns] : columns}
          getRowId={(r) => r.id}
          loading={devices.isLoading || devices.isFetching}
          disableRowSelectionOnClick
          paginationMode="server"
          sortingMode="server"
          rowCount={total}
          paginationModel={paginationModel}
          onPaginationModelChange={setPaginationModel}
          sortModel={sortModel}
          onSortModelChange={(m) => { setSortModel(m); setPaginationModel((pm) => ({ ...pm, page: 0 })) }}
          pageSizeOptions={[25, 50, 100]}
        />
      </Box>
      <Snackbar open={batchMsg !== null} autoHideDuration={5000} onClose={() => { setBatchMsg(null) }}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}>
        <MuiAlert severity={batchMsg?.ok ? 'success' : 'error'} variant="filled" onClose={() => { setBatchMsg(null) }}>
          {batchMsg?.msg ?? ''}
        </MuiAlert>
      </Snackbar>

      {createOpen && (
        <CreateDeviceDialog
          isSuper={isSuper}
          tenants={tenantOpts}
          groups={groupOpts}
          onClose={() => { setCreateOpen(false) }}
          onCreated={() => { setCreateOpen(false); invalidate() }}
        />
      )}
      {editFor && (
        <EditDeviceDialog
          device={editFor}
          groups={groupOpts}
          onClose={() => { setEditFor(null) }}
          onSaved={() => { setEditFor(null); invalidate() }}
        />
      )}
      {configFor && <ConfigDialog device={configFor} onClose={() => { setConfigFor(null) }} />}
      {monitorFor && <DeviceMonitorDialog device={monitorFor} onClose={() => { setMonitorFor(null) }} />}
      {groupsOpen && (
        <GroupsDialog isSuper={isSuper} tenants={tenantOpts} onClose={() => { setGroupsOpen(false) }} />
      )}
      {discoverOpen && (
        <DiscoveredDialog
          tenants={tenantOpts}
          groups={groupOpts}
          onClose={() => { setDiscoverOpen(false) }}
          onChanged={invalidate}
        />
      )}
    </Box>
  )
}

function DiscoveredDialog(props: {
  tenants: TenantOpt[]
  groups: TenantOpt[]
  onClose: () => void
  onChanged: () => void
}) {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const t = useT()
  const discovered = useQuery({ queryKey: ['discovered'], queryFn: () => api.listDiscovered(), refetchInterval: 15000 })
  const [approveSn, setApproveSn] = useState<string | null>(null)

  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['discovered'] })
  }
  const ignore = useMutation({ mutationFn: (sn: string) => api.ignoreDiscovered(sn), onSuccess: refresh })

  return (
    <Dialog open onClose={props.onClose} fullWidth maxWidth="sm">
      <DialogTitle>{t('发现的设备（未注册）')}</DialogTitle>
      <DialogContent>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>
          {t('这些 SN 正在向 broker 上报但还没注册。确认后才会建为正式设备并开始入库。')}
        </Typography>
        {(discovered.data ?? []).length === 0 && (
          <Typography color="text.secondary" sx={{ py: 2 }}>
            {t('暂无发现的设备。')}
          </Typography>
        )}
        <List dense>
          {(discovered.data ?? []).map((d: Discovered) => (
            <ListItem
              key={d.sn}
              secondaryAction={
                <Stack direction="row" spacing={1}>
                  <Button size="small" variant="contained" onClick={() => { setApproveSn(d.sn) }}>
                    {t('添加')}
                  </Button>
                  <Button
                    size="small"
                    color="inherit"
                    onClick={() => {
                      void confirm({
                        title: t('忽略设备'),
                        message: `${t('忽略')}「${d.sn}」${t('忽略后不再出现')}`,
                        confirmText: t('忽略'),
                      }).then((ok) => { if (ok) ignore.mutate(d.sn) })
                    }}
                  >
                    {t('忽略')}
                  </Button>
                </Stack>
              }
            >
              <ListItemText
                primary={d.sn}
                secondary={`${String(d.msg_count)} ${t('条')} · ${t('最后')} ${dayjs(d.last_seen).format('MM-DD HH:mm:ss')}${
                  d.lat !== undefined && d.lon !== undefined ? ` · ${d.lat.toFixed(4)},${d.lon.toFixed(4)}` : ''
                }`}
              />
            </ListItem>
          ))}
        </List>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('关闭')}</Button>
      </DialogActions>

      {approveSn !== null && (
        <ApproveDialog
          sn={approveSn}
          tenants={props.tenants}
          groups={props.groups}
          onClose={() => { setApproveSn(null) }}
          onApproved={() => {
            setApproveSn(null)
            refresh()
            props.onChanged()
          }}
        />
      )}
    </Dialog>
  )
}

function ApproveDialog(props: {
  sn: string
  tenants: TenantOpt[]
  groups: TenantOpt[]
  onClose: () => void
  onApproved: () => void
}) {
  const t = useT()
  const [name, setName] = useState(props.sn)
  const [scenario, setScenario] = useState('asset')
  const [tenantId, setTenantId] = useState('')
  const [groupId, setGroupId] = useState('')

  const approve = useMutation({
    mutationFn: () =>
      api.approveDiscovered(props.sn, { tenant_id: tenantId, name, scenario, group_id: groupId }),
    onSuccess: props.onApproved,
  })

  return (
    <Dialog open onClose={props.onClose} fullWidth>
      <DialogTitle>{t('确认添加')} · {props.sn}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          <FormControl size="small" fullWidth>
            <InputLabel id="at-label">{t('租户')}</InputLabel>
            <Select labelId="at-label" label={t('租户')} value={tenantId} onChange={(e) => { setTenantId(e.target.value) }}>
              {props.tenants.map((tn) => (
                <MenuItem key={tn.id} value={tn.id}>{tn.name}</MenuItem>
              ))}
            </Select>
          </FormControl>
          <TextField label={t('名称')} value={name} onChange={(e) => { setName(e.target.value) }} size="small" />
          <FormControl size="small" fullWidth>
            <InputLabel id="as-label">{t('场景')}</InputLabel>
            <Select labelId="as-label" label={t('场景')} value={scenario} onChange={(e) => { setScenario(e.target.value) }}>
              {SCENARIOS.map((s) => (
                <MenuItem key={s} value={s}>{s}</MenuItem>
              ))}
            </Select>
          </FormControl>
          <FormControl size="small" fullWidth>
            <InputLabel id="ag2-label">{t('分组')}</InputLabel>
            <Select labelId="ag2-label" label={t('分组')} value={groupId} onChange={(e) => { setGroupId(e.target.value) }}>
              <MenuItem value="">{t('（无）')}</MenuItem>
              {props.groups.map((g) => (
                <MenuItem key={g.id} value={g.id}>{g.name}</MenuItem>
              ))}
            </Select>
          </FormControl>
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('取消')}</Button>
        <Button variant="contained" disabled={tenantId === '' || approve.isPending} onClick={() => { approve.mutate() }}>
          {t('确认添加')}
        </Button>
      </DialogActions>
    </Dialog>
  )
}

function CreateDeviceDialog(props: {
  isSuper: boolean
  tenants: TenantOpt[]
  groups: TenantOpt[]
  onClose: () => void
  onCreated: () => void
}) {
  const t = useT()
  const [sn, setSn] = useState('')
  const [name, setName] = useState('')
  const [imei, setImei] = useState('')
  const [scenario, setScenario] = useState('asset')
  const [tenantId, setTenantId] = useState('')
  const [groupId, setGroupId] = useState('')

  const create = useMutation({
    mutationFn: () =>
      api.createDevice({
        sn,
        name,
        imei,
        scenario,
        group_id: groupId,
        ...(props.isSuper ? { tenant_id: tenantId } : {}),
      }),
    onSuccess: props.onCreated,
  })
  const valid = sn !== '' && (!props.isSuper || tenantId !== '')

  return (
    <Dialog open onClose={props.onClose} fullWidth>
      <DialogTitle>{t('新增设备')}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          {props.isSuper && (
            <FormControl size="small" fullWidth>
              <InputLabel id="t-label">{t('租户')}</InputLabel>
              <Select labelId="t-label" label={t('租户')} value={tenantId} onChange={(e) => { setTenantId(e.target.value) }}>
                {props.tenants.map((tn) => (
                  <MenuItem key={tn.id} value={tn.id}>{tn.name}</MenuItem>
                ))}
              </Select>
            </FormControl>
          )}
          <TextField label={t('SN（设备序列号 = MQTT clientId）')} value={sn} onChange={(e) => { setSn(e.target.value) }} size="small" />
          <TextField label={t('名称')} value={name} onChange={(e) => { setName(e.target.value) }} size="small" />
          <TextField label="IMEI" value={imei} onChange={(e) => { setImei(e.target.value) }} size="small" />
          <FormControl size="small" fullWidth>
            <InputLabel id="s-label">{t('场景')}</InputLabel>
            <Select labelId="s-label" label={t('场景')} value={scenario} onChange={(e) => { setScenario(e.target.value) }}>
              {SCENARIOS.map((s) => (
                <MenuItem key={s} value={s}>{s}</MenuItem>
              ))}
            </Select>
          </FormControl>
          <FormControl size="small" fullWidth>
            <InputLabel id="g-label">{t('分组')}</InputLabel>
            <Select labelId="g-label" label={t('分组')} value={groupId} onChange={(e) => { setGroupId(e.target.value) }}>
              <MenuItem value="">{t('（无）')}</MenuItem>
              {props.groups.map((g) => (
                <MenuItem key={g.id} value={g.id}>{g.name}</MenuItem>
              ))}
            </Select>
          </FormControl>
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('取消')}</Button>
        <Button variant="contained" disabled={!valid || create.isPending} onClick={() => { create.mutate() }}>
          {t('创建')}
        </Button>
      </DialogActions>
    </Dialog>
  )
}

function EditDeviceDialog(props: { device: Device; groups: TenantOpt[]; onClose: () => void; onSaved: () => void }) {
  const t = useT()
  const [name, setName] = useState(props.device.name)
  const [scenario, setScenario] = useState(props.device.scenario ?? 'asset')
  const [imei, setImei] = useState(props.device.imei ?? '')
  const [groupId, setGroupId] = useState(props.device.group_id ?? '')
  const [owner, setOwner] = useState(props.device.owner ?? '')
  const [contact, setContact] = useState(props.device.contact ?? '')
  const [plate, setPlate] = useState(props.device.plate ?? '')
  const [driver, setDriver] = useState(props.device.driver ?? '')
  const [note, setNote] = useState(props.device.note ?? '')
  const [simExpiry, setSimExpiry] = useState(props.device.sim_expiry ?? '')

  const save = useMutation({
    mutationFn: () =>
      api.updateDevice(props.device.id, {
        name, scenario, imei, group_id: groupId,
        owner: owner || null, contact: contact || null, plate: plate || null,
        driver: driver || null, note: note || null, sim_expiry: simExpiry || null,
      }),
    onSuccess: props.onSaved,
  })

  return (
    <Dialog open onClose={props.onClose} fullWidth>
      <DialogTitle>{t('编辑设备')} · {props.device.sn}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          <TextField
            label={t('SN（设备序列号，不可改）')}
            value={props.device.sn}
            size="small"
            disabled
            helperText={t('SN 是设备的 MQTT 身份，修改会导致设备数据无法关联')}
          />
          <TextField label={t('名称')} value={name} onChange={(e) => { setName(e.target.value) }} size="small" />
          <TextField label="IMEI" value={imei} onChange={(e) => { setImei(e.target.value) }} size="small" />
          <FormControl size="small" fullWidth>
            <InputLabel id="es-label">{t('场景')}</InputLabel>
            <Select labelId="es-label" label={t('场景')} value={scenario} onChange={(e) => { setScenario(e.target.value) }}>
              {SCENARIOS.map((s) => (
                <MenuItem key={s} value={s}>{s}</MenuItem>
              ))}
            </Select>
          </FormControl>
          <FormControl size="small" fullWidth>
            <InputLabel id="eg-label">{t('分组')}</InputLabel>
            <Select labelId="eg-label" label={t('分组')} value={groupId} onChange={(e) => { setGroupId(e.target.value) }}>
              <MenuItem value="">{t('（无）')}</MenuItem>
              {props.groups.map((g) => (
                <MenuItem key={g.id} value={g.id}>{g.name}</MenuItem>
              ))}
            </Select>
          </FormControl>

          <Typography variant="caption" color="text.secondary">{t('业务信息（选填）')}</Typography>
          {/* Two-per-row on desktop, single column on mobile. */}
          <Box sx={{ display: 'grid', gridTemplateColumns: { xs: '1fr', sm: '1fr 1fr' }, gap: 2 }}>
            <TextField label={t('负责人')} value={owner} onChange={(e) => { setOwner(e.target.value) }} size="small" />
            <TextField label={t('联系方式')} value={contact} onChange={(e) => { setContact(e.target.value) }} size="small" />
            <TextField label={t('车牌')} value={plate} onChange={(e) => { setPlate(e.target.value) }} size="small" />
            <TextField label={t('司机')} value={driver} onChange={(e) => { setDriver(e.target.value) }} size="small" />
            <TextField label={t('SIM 到期日')} type="date" value={simExpiry}
              slotProps={{ inputLabel: { shrink: true } }}
              onChange={(e) => { setSimExpiry(e.target.value) }} size="small" />
          </Box>
          <TextField label={t('备注')} value={note} onChange={(e) => { setNote(e.target.value) }} size="small" fullWidth multiline minRows={2} />
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('取消')}</Button>
        <Button variant="contained" disabled={save.isPending} onClick={() => { save.mutate() }}>
          {t('保存')}
        </Button>
      </DialogActions>
    </Dialog>
  )
}

const ACTION_CMDS: { cmd: string; label: string; danger?: boolean; payload?: Record<string, number> }[] = [
  { cmd: 'cellinfo', label: '基站定位' },
  { cmd: 'wifiscan', label: 'WiFi 扫描' },
  { cmd: 'gpsdiag', label: 'GPS 诊断' },
  { cmd: 'sleep', label: '进入休眠(P1)', danger: true, payload: { mode: 1 } },
  { cmd: 'wake', label: '唤醒' },
  { cmd: 'reboot', label: '重启', danger: true },
]

function numOr(v: unknown): number {
  return typeof v === 'number' ? v : 0
}
function strOr(v: unknown): string {
  return typeof v === 'string' ? v : ''
}
function readCon(p: Record<string, unknown>, k: string): { v: number; t: number; snr: number } | null {
  const o = p[k]
  if (o !== null && typeof o === 'object') {
    const r = o as Record<string, unknown>
    return { v: numOr(r.v), t: numOr(r.t), snr: numOr(r.snr) }
  }
  return null
}

const FIX_LABEL: Record<string, string> = { none: '无定位', '2d': '2D 定位', '3d': '3D 定位', lbs: '基站/WiFi' }
const MONO_SX = { m: 0, p: 1, bgcolor: 'action.hover', borderRadius: 1, fontSize: 12, overflow: 'auto', whiteSpace: 'pre-wrap' } as const

// CmdResult renders a command's ack_payload as a human-friendly view per command type.
function CmdResult({ cmd, payload }: { cmd: string; payload: Record<string, unknown> }) {
  const t = useT()
  if (cmd === 'gpsdiag') {
    const fix = strOr(payload.fix)
    const cons: [string, string][] = [
      ['GPS', 'gps'],
      ['北斗', 'bds'],
      ['GLONASS', 'glo'],
      ['QZSS', 'qzss'],
    ]
    return (
      <Box sx={{ p: 1 }}>
        <Stack direction="row" spacing={1} sx={{ mb: 1, flexWrap: 'wrap', gap: 0.5 }}>
          <Chip size="small" color={fix === '3d' || fix === '2d' ? 'success' : 'default'} label={`${t('定位')} ${t(FIX_LABEL[fix] ?? fix)}`} />
          <Chip size="small" label={`${t('参与卫星')} ${String(numOr(payload.used))}`} />
          <Chip size="small" label={`HDOP ${String(numOr(payload.hdop))}`} />
        </Stack>
        <Box sx={{ display: 'grid', gridTemplateColumns: 'auto repeat(3, 1fr)', columnGap: 1.5, rowGap: 0.5 }}>
          {['星座', '可见', '有信号', '最强SNR'].map((h) => (
            <Typography key={h} variant="caption" sx={{ fontWeight: 700 }}>
              {t(h)}
            </Typography>
          ))}
          {cons.map(([label, key]) => {
            const c = readCon(payload, key)
            return (
              <Fragment key={key}>
                <Typography variant="body2">{t(label)}</Typography>
                <Typography variant="body2">{c ? c.v : 0}</Typography>
                <Typography variant="body2">{c ? c.t : 0}</Typography>
                <Typography variant="body2">{c && c.snr > 0 ? `${String(c.snr)} dBHz` : '—'}</Typography>
              </Fragment>
            )
          })}
        </Box>
        <Typography variant="caption" color="text.disabled" sx={{ display: 'block', mt: 0.5, fontSize: 10, lineHeight: 1.3 }}>
          {t('可见 ≥ 有信号 ≥ 参与定位；仅参与定位的卫星用于解算，故上方计数大于“参与定位”。')}
        </Typography>
      </Box>
    )
  }
  if (cmd === 'cellinfo') {
    return (
      <Box sx={{ p: 1 }}>
        <Typography variant="body2">
          {t('扫描到基站')} <b>{String(numOr(payload.n))}</b>{t('个（驻留 + 邻区，已用于基站定位）')}
        </Typography>
      </Box>
    )
  }
  if (cmd === 'wifiscan') {
    return (
      <Box sx={{ p: 1 }}>
        <Typography variant="body2">{payload.busy === true ? t('设备忙，请稍后重试') : t('已启动 WiFi 扫描，完成后会更新位置')}</Typography>
      </Box>
    )
  }
  if (cmd === 'at') {
    return (
      <Box component="pre" sx={MONO_SX}>
        {strOr(payload.rsp) || t('(无响应)')}
      </Box>
    )
  }
  if (cmd === 'reboot') {
    return (
      <Box sx={{ p: 1 }}>
        <Typography variant="body2">{t('设备已确认并重启')}</Typography>
      </Box>
    )
  }
  return (
    <Box component="pre" sx={MONO_SX}>
      {JSON.stringify(payload, null, 2)}
    </Box>
  )
}

function readArr(p: Record<string, unknown>, k: string): Record<string, unknown>[] {
  const a = p[k]
  if (!Array.isArray(a)) return []
  return a.filter((x): x is Record<string, unknown> => typeof x === 'object' && x !== null)
}
function boolOr(v: unknown): boolean {
  return typeof v === 'boolean' ? v : false
}

const LOC_CELL_COLS = ['主', 'MCC', 'MNC', 'TAC', 'CID', 'PCI', 'RSRP', 'RSSI']
const LOC_WIFI_COLS = ['MAC', 'RSSI', '信道']

function LocinfoView({ info }: { info: Locinfo }) {
  const t = useT()
  const when = dayjs(info.received_at).format('MM-DD HH:mm:ss')
  const gridSx = (n: number) =>
    ({ display: 'grid', gridTemplateColumns: `repeat(${String(n)}, auto)`, columnGap: 1.5, rowGap: 0.5, minWidth: 'max-content', mt: 0.5 }) as const

  if (info.src === 'cell') {
    const cells = readArr(info.payload, 'cells')
    return (
      <Box sx={{ mb: 1.5 }}>
        <Typography variant="caption" color="text.secondary">
          {t('基站')} · {cells.length} {t('个')} · {when}
        </Typography>
        <Box sx={{ overflowX: 'auto' }}>
          <Box sx={gridSx(LOC_CELL_COLS.length)}>
            {LOC_CELL_COLS.map((h) => (
              <Typography key={h} variant="caption" sx={{ fontWeight: 700 }}>{t(h)}</Typography>
            ))}
            {cells.map((c) => (
              <Fragment key={`${String(numOr(c.cid))}-${String(numOr(c.pci))}`}>
                <Typography variant="body2">{boolOr(c.pri) ? '★' : ''}</Typography>
                <Typography variant="body2">{numOr(c.mcc)}</Typography>
                <Typography variant="body2">{numOr(c.mnc)}</Typography>
                <Typography variant="body2">{numOr(c.tac)}</Typography>
                <Typography variant="body2">{numOr(c.cid)}</Typography>
                <Typography variant="body2">{numOr(c.pci)}</Typography>
                <Typography variant="body2">{numOr(c.rsrp)} dBm</Typography>
                <Typography variant="body2">{numOr(c.rssi)} dBm</Typography>
              </Fragment>
            ))}
          </Box>
        </Box>
      </Box>
    )
  }

  const aps = readArr(info.payload, 'aps')
  return (
    <Box sx={{ mb: 1.5 }}>
      <Typography variant="caption" color="text.secondary">
        WiFi · {aps.length} {t('个')} · {when}
      </Typography>
      <Box sx={{ overflowX: 'auto' }}>
        <Box sx={gridSx(LOC_WIFI_COLS.length)}>
          {LOC_WIFI_COLS.map((h) => (
            <Typography key={h} variant="caption" sx={{ fontWeight: 700 }}>{t(h)}</Typography>
          ))}
          {aps.map((a) => (
            <Fragment key={strOr(a.mac)}>
              <Typography variant="body2" sx={{ fontFamily: 'monospace' }}>{strOr(a.mac)}</Typography>
              <Typography variant="body2">{numOr(a.rssi)} dBm</Typography>
              <Typography variant="body2">{numOr(a.ch)}</Typography>
            </Fragment>
          ))}
        </Box>
      </Box>
    </Box>
  )
}

function fmtPush(payload: Record<string, unknown>): string {
  const parts: string[] = []
  // Include the power-save fields (pm/wake/w0/w1/log) too — a push that only changed
  // 省电策略 previously rendered as "(空)", hiding exactly what it changed.
  for (const k of ['loc', 'status', 'move', 'agnss', 'pm', 'wake', 'w0', 'w1', 'log'] as const) {
    const v = payload[k]
    if (typeof v === 'number' || typeof v === 'boolean' || typeof v === 'string') {
      parts.push(`${k}=${String(v)}`)
    }
  }
  return parts.join(' ') || '(空)'
}

// 分钟/日 ↔ "HH:MM"（时段休眠用，UTC）
function minToHHMM(m: number): string {
  const mm = (((m || 0) % 1440) + 1440) % 1440
  return `${String(Math.floor(mm / 60)).padStart(2, '0')}:${String(mm % 60).padStart(2, '0')}`
}
function hhmmToMin(s: string): number {
  const [h, m] = s.split(':')
  return Math.max(0, Math.min(1439, (Number(h) || 0) * 60 + (Number(m) || 0)))
}

function ConfigForm(props: {
  deviceId: string
  seedEnabled: boolean
  initial: { loc: number; status: number; move: boolean; agnss: number; pm: number; wake: number; w0: number; w1: number; log: number }
  onSaved: () => void
}) {
  const t = useT()
  const [loc, setLoc] = useState(String(props.initial.loc))
  const [status, setStatus] = useState(String(props.initial.status))
  const [move, setMove] = useState(props.initial.move)
  const [agnss, setAgnss] = useState(String(props.initial.agnss))
  const [pm, setPm] = useState(props.initial.pm)
  // 汇报周期以"分钟"呈现更直观(存储仍是秒)：范围 3min–7天(10080min)
  const [wakeMin, setWakeMin] = useState(String(Math.round(props.initial.wake / 60)))
  const [w0, setW0] = useState(minToHHMM(props.initial.w0))
  const [w1, setW1] = useState(minToHHMM(props.initial.w1))
  const [log, setLog] = useState(props.initial.log !== 0)
  // 种子定位是服务端行为(是否给设备注入 LBS 参考坐标),用独立开关即时生效(不随配置保存)。
  const [seed, setSeed] = useState(props.seedEnabled)
  // Optimistic toggle: on failure revert to the previous state so the switch never
  // lies about the server's actual setting.
  const seedMut = useMutation({
    mutationFn: (v: boolean) => api.setSeed(props.deviceId, v),
    onError: (_e, v) => { setSeed(!v) },
  })

  const save = useMutation({
    mutationFn: () => {
      // Clamp every interval to its documented range so a typo/blank/negative/NaN can
      // never be pushed to the device (previously only `wake` was clamped).
      const clamp = (s: string, lo: number, hi: number, def: number) => {
        const n = Math.round(Number(s))
        return Number.isFinite(n) ? Math.max(lo, Math.min(hi, n)) : def
      }
      const wakeSec = Math.max(180, Math.min(604800, (Number(wakeMin) || 30) * 60))
      return api.putConfig(props.deviceId, {
        loc: clamp(loc, 1, 1800, 10), status: clamp(status, 5, 3600, 60), move,
        agnss: clamp(agnss, 0, 120, 90),
        pm, wake: wakeSec, w0: hhmmToMin(w0), w1: hhmmToMin(w1), log: log ? 1 : 0,
      })
    },
    onSuccess: props.onSaved,
  })

  return (
    <Stack spacing={2}>
      <TextField label={t('定位上报间隔（秒，1–1800）')} value={loc} onChange={(e) => { setLoc(e.target.value) }} size="small" type="number" />
      <TextField label={t('状态上报间隔（秒，5–3600）')} value={status} onChange={(e) => { setStatus(e.target.value) }} size="small" type="number" />
      <FormControlLabel
        control={<Switch checked={move} onChange={(e) => { setMove(e.target.checked) }} />}
        label={t('位移触发自动上报（省流量）')}
      />
      <TextField label={t('AGNSS 缓存复用（分钟，0=关闭，0–120）')} value={agnss} onChange={(e) => { setAgnss(e.target.value) }} size="small" type="number" />
      <FormControlLabel
        control={<Switch checked={seed} onChange={(e) => { const v = e.target.checked; setSeed(v); seedMut.mutate(v) }} />}
        label={t('种子定位（服务端注入 LBS 参考坐标加速定位；GNSS 定不上位时可关闭排查，立即生效）')}
      />
      {seedMut.isError && (
        <Typography variant="caption" color="error">{t('种子定位设置失败，已还原')}</Typography>
      )}

      <FormControl size="small" fullWidth>
        <InputLabel id="pm-profile-label">{t('省电策略')}</InputLabel>
        <Select
          labelId="pm-profile-label"
          label={t('省电策略')}
          value={pm}
          onChange={(e) => { setPm(e.target.value) }}
        >
          <MenuItem value={0}>{t('常连（P0 追踪，不休眠）')}</MenuItem>
          <MenuItem value={1}>{t('占空比休眠（P1，周期唤醒上报）')}</MenuItem>
          <MenuItem value={2}>{t('时段休眠（P1，指定时段休眠）')}</MenuItem>
        </Select>
      </FormControl>
      {pm === 1 && (
        <TextField label={t('汇报周期（分钟，3–10080；休眠时每隔此间隔唤醒做一次基站/WiFi/GPS定位上报）')} value={wakeMin} onChange={(e) => { setWakeMin(e.target.value) }} size="small" type="number" />
      )}
      {pm === 2 && (
        <Stack direction="row" spacing={2}>
          <TextField label={t('休眠起（UTC）')} value={w0} onChange={(e) => { setW0(e.target.value) }} size="small" type="time" slotProps={{ inputLabel: { shrink: true } }} fullWidth />
          <TextField label={t('休眠止（UTC）')} value={w1} onChange={(e) => { setW1(e.target.value) }} size="small" type="time" slotProps={{ inputLabel: { shrink: true } }} fullWidth />
        </Stack>
      )}

      <FormControlLabel
        control={<Switch checked={log} onChange={(e) => { setLog(e.target.checked) }} />}
        label={t('串口日志输出（排障用；关闭后设备不再向调试串口打印，省电/减少占用，重启沿用）')}
      />

      <Box>
        <Button variant="contained" disabled={save.isPending} onClick={() => { save.mutate() }}>
          {t('下发配置')}
        </Button>
      </Box>
    </Stack>
  )
}

// DeviceMonitorDialog shows a live mini-map + status snapshot for one device.
function DeviceMonitorDialog(props: { device: Device; onClose: () => void }) {
  const t = useT()
  const d = props.device
  const live = useLive((s) => s.positions[d.sn])
  const snapQ = useQuery({ queryKey: ['snapshot', d.id], queryFn: () => api.getSnapshot(d.id), refetchInterval: 4000 })
  const snap = snapQ.data

  // Satellite constellation detail (gpsdiag) — polled on demand while expanded.
  const [showSat, setShowSat] = useState(false)
  useEffect(() => {
    if (!showSat) return
    const fire = () => { void api.sendCommand(d.id, { cmd: 'gpsdiag' }) }
    fire()
    const timer = window.setInterval(fire, 30000)
    return () => { window.clearInterval(timer) }
  }, [showSat, d.id])
  const cmdsQ = useQuery({
    queryKey: ['commands', d.id],
    queryFn: () => api.listCommands(d.id),
    enabled: showSat,
    refetchInterval: 5000,
  })
  const diag = useMemo(() => {
    const g = (cmdsQ.data ?? []).find((c) => c.cmd === 'gpsdiag' && c.ack_payload)
    return g?.ack_payload
  }, [cmdsQ.data])

  const lat = live?.lat ?? snap?.lat ?? d.lat
  const lon = live?.lon ?? snap?.lon ?? d.lon
  const online = live?.online ?? snap?.online ?? d.online
  const markers: MapMarker[] =
    lat != null && lon != null ? [{ sn: d.sn, lat, lon, label: d.name || d.sn, online, cog: live?.cog }] : []

  const ts = live?.ts ?? snap?.ts
  const fix = live?.fix ?? snap?.fix
  const spd = live?.spd ?? snap?.spd
  const altV = live?.alt ?? snap?.alt
  const cogV = live?.cog ?? snap?.cog
  const rows: [string, string][] = [
    [t('状态'), online ? t('在线') : t('离线')],
    [t('定位'), fix ? t(FIX_LABEL[fix] ?? fix) : '—'],
    [t('纬度'), lat != null ? lat.toFixed(6) : '—'],
    [t('经度'), lon != null ? lon.toFixed(6) : '—'],
    [t('速度'), spd != null ? `${spd.toFixed(1)} km/h` : '—'],
    [t('海拔'), altV != null ? `${altV.toFixed(1)} m` : '—'],
    [t('航向'), cogV != null ? `${String(Math.round(cogV))}°` : '—'],
    [t('卫星'), snap?.sat != null ? String(snap.sat) : '—'],
    [t('信号'), snap?.rsrp ? `${String(snap.rsrp)} dBm` : '—'],
    [t('信号强度'), snap?.rssi ? `${String(snap.rssi)} dBm` : '—'],
    [t('电量'), snap?.battery != null ? `${String(snap.battery)}%` : '—'],
    [t('开机'), fmtUptime(snap?.uptime)],
    [t('固件'), strOr(snap?.fw) || '—'],
    [t('更新'), ts ? dayjs.unix(ts).format('MM-DD HH:mm:ss') : '—'],
    ['SN', d.sn],
    ['IMEI', orDash(d.imei)],
    // SIM card identity: snapshot (latest telemetry) is fresher than the grid row.
    ['ICCID', orDash(snap?.iccid ?? d.iccid)],
    ['IMSI', orDash(snap?.imsi)],
    ...(snap?.msisdn ? [['MSISDN', snap.msisdn] as [string, string]] : []),
  ]

  return (
    <Dialog open onClose={props.onClose} fullWidth maxWidth="md">
      <DialogTitle>{d.name || d.sn} · {t('实时监控')}</DialogTitle>
      <DialogContent dividers sx={{ p: 0 }}>
        <Box sx={{ height: 320, position: 'relative' }}>
          {markers.length > 0 ? (
            <MapView markers={markers} selected={d.sn} autoFit />
          ) : (
            <Box sx={{ height: '100%', display: 'flex', alignItems: 'center', justifyContent: 'center' }}>
              <Typography color="text.secondary" variant="body2">{t('暂无位置（设备尚未定位）')}</Typography>
            </Box>
          )}
        </Box>
        <Box sx={{ p: 2, display: 'grid', gridTemplateColumns: 'auto 1fr auto 1fr', columnGap: 2, rowGap: 0.75 }}>
          {rows.map(([k, v]) => (
            <Fragment key={k}>
              <Typography variant="body2" color="text.secondary">{k}</Typography>
              <Typography variant="body2" sx={{ fontVariantNumeric: 'tabular-nums' }}>{v}</Typography>
            </Fragment>
          ))}
        </Box>
        <Box sx={{ px: 2, pb: 2 }}>
          <Button size="small" onClick={() => { setShowSat((s) => !s) }}>
            {showSat ? t('收起卫星详情') : t('卫星星座详情')}
          </Button>
          {showSat && (diag
            ? <CmdResult cmd="gpsdiag" payload={diag} />
            : <Typography variant="body2" color="text.secondary" sx={{ px: 1 }}>{t('获取中…（约 30s 刷新一次）')}</Typography>)}
        </Box>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('关闭')}</Button>
      </DialogActions>
    </Dialog>
  )
}

function ConfigDialog(props: { device: Device; onClose: () => void }) {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const t = useT()
  const id = props.device.id
  const cfg = useQuery({ queryKey: ['config', id], queryFn: () => api.getConfig(id), refetchInterval: 5000 })
  // 实时电源状态(运行档 + 距下次唤醒)来自 snapshot(遥测)，与"reported 省电策略(profile)"是两回事：
  // profile 是设定的休息策略，power_mode 是设备此刻实际所处档位。
  const snapQ = useQuery({ queryKey: ['snapshot', id], queryFn: () => api.getSnapshot(id), refetchInterval: 5000 })
  const history = useQuery({ queryKey: ['config-history', id], queryFn: () => api.configHistory(id), refetchInterval: 8000 })
  const commands = useQuery({ queryKey: ['commands', id], queryFn: () => api.listCommands(id), refetchInterval: 5000 })
  const locinfo = useQuery({ queryKey: ['locinfo', id], queryFn: () => api.getLocinfo(id), refetchInterval: 8000 })
  const lbsHist = useQuery({ queryKey: ['lbs-history', id], queryFn: () => api.listLbs(id), refetchInterval: 8000 })
  const [expandedCmd, setExpandedCmd] = useState<number | null>(null)
  const [locateMsg, setLocateMsg] = useState<string | null>(null)
  const locate = useMutation({
    mutationFn: () => api.locate(id),
    onSuccess: (r) => {
      if (r.pending || r.lat == null || r.lon == null) {
        setLocateMsg(t('定位请求已下发，设备回传后地图会自动更新。'))
      } else {
        setLocateMsg(`${t('已定位')}：${r.lat.toFixed(5)}, ${r.lon.toFixed(5)}${t('（精度约 ±')}${String(r.radius ?? 0)}${t('m）')}`)
      }
      void qc.invalidateQueries({ queryKey: ['positions'] })
      void qc.invalidateQueries({ queryKey: ['devices'] })
    },
    onError: () => { setLocateMsg(null) }, // error rendered via ErrorAlert below
  })

  const reported = cfg.data?.reported
  const desired = cfg.data?.desired
  // 休眠中(P1/P2)时设备只响应"唤醒"，服务端会拒绝其它下行命令；据此禁用非唤醒动作，
  // 避免操作者对着睡着的设备发命令、以为生效实则被拒。
  const sleeping = snapQ.data?.power_mode === 1 || snapQ.data?.power_mode === 2

  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ['config', id] })
    void qc.invalidateQueries({ queryKey: ['config-history', id] })
  }

  const send = useMutation({
    mutationFn: (v: { cmd: string; payload?: Record<string, number> }) =>
      api.sendCommand(id, { cmd: v.cmd, ...(v.payload ?? {}) }),
    onSuccess: () => { void qc.invalidateQueries({ queryKey: ['commands', id] }) },
  })

  return (
    <Dialog open onClose={props.onClose} fullWidth maxWidth="sm">
      <DialogTitle>
        {t('设备配置')} · {props.device.name || props.device.sn}
        {desired &&
          (cfg.data?.confirmed ? (
            <Chip size="small" color="success" label={t('已确认')} sx={{ ml: 1 }} />
          ) : (
            <Chip size="small" color="warning" label={t('待设备确认')} sx={{ ml: 1 }} />
          ))}
      </DialogTitle>
      <DialogContent dividers>
        <Typography variant="subtitle2" sx={{ mb: 1 }}>
          {t('设备当前生效（reported）')}
        </Typography>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>
          {reported
            ? `${t('定位')} ${String(reported.loc)}s · ${t('状态')} ${String(reported.status)}s · ${t('位移触发')} ${reported.move ? t('开') : t('关')} · AGNSS ${String(reported.agnss)}min · ${t('省电策略')} ${t(reported.pm === 2 ? '时段休眠' : reported.pm === 1 ? '占空比休眠' : '常连')} · ${t('串口日志')} ${reported.log === 0 ? t('关') : t('开')}`
            : t('设备尚未回报配置')}
        </Typography>
        {snapQ.data?.power_mode != null && (
          <Typography variant="body2" sx={{ mb: 2, fontWeight: 600 }} color={snapQ.data.power_mode === 0 ? 'success.main' : 'warning.main'}>
            {t('当前电源')}：{t(snapQ.data.power_mode === 1 ? '在线待机(P1)' : snapQ.data.power_mode === 2 ? '长待机(P2)' : snapQ.data.power_mode === 3 ? '关机(P3)' : '追踪(P0)')}
            {snapQ.data.lpm != null ? ` · ${t('硬件休眠确认')} ${String(snapQ.data.lpm)} ${t('次')}` : ''}
          </Typography>
        )}

        <Typography variant="subtitle2" sx={{ mb: 1 }}>
          {t('下发新配置')}
        </Typography>
        {cfg.isLoading ? (
          <Typography variant="body2" color="text.secondary">{t('加载中…')}</Typography>
        ) : (
          <ConfigForm
            deviceId={id}
            seedEnabled={props.device.seed_enabled ?? true}
            // Seed from the pending desired config first, then the device's reported one,
            // then defaults — so the form shows what was last requested instead of snapping
            // back to stale reported values while a push is still awaiting confirm.
            initial={{
              loc: desired?.loc ?? reported?.loc ?? 10,
              status: desired?.status ?? reported?.status ?? 60,
              move: desired?.move ?? reported?.move ?? true,
              agnss: desired?.agnss ?? reported?.agnss ?? 90,
              pm: desired?.pm ?? reported?.pm ?? 0,
              wake: desired?.wake ?? reported?.wake ?? 1800,
              w0: desired?.w0 ?? reported?.w0 ?? 0,
              w1: desired?.w1 ?? reported?.w1 ?? 0,
              log: desired?.log ?? reported?.log ?? 1,
            }}
            onSaved={refresh}
          />
        )}

        <Divider sx={{ my: 2 }} />
        <Typography variant="subtitle2" sx={{ mb: 1 }}>
          {t('动作命令')}
        </Typography>
        {sleeping && (
          <Typography variant="body2" color="warning.main" sx={{ mb: 1 }}>
            {t('设备休眠中：除“唤醒”外的命令会被拒绝，请先唤醒。')}
          </Typography>
        )}
        <Stack direction="row" spacing={1} sx={{ flexWrap: 'wrap', gap: 1 }}>
          {ACTION_CMDS.map((a) => (
            <Button
              key={a.cmd}
              size="small"
              variant="outlined"
              color={a.danger ? 'error' : 'primary'}
              disabled={send.isPending || (sleeping && a.cmd !== 'wake')}
              onClick={() => {
                if (a.danger) {
                  void confirm({ title: t(a.label), message: `${t('确定对')}「${props.device.name || props.device.sn}」${t('执行')}「${t(a.label)}」${t('吗？')}`, confirmText: t(a.label), danger: true })
                    .then((ok) => { if (ok) send.mutate({ cmd: a.cmd, payload: a.payload }) })
                } else {
                  send.mutate({ cmd: a.cmd, payload: a.payload })
                }
              }}
            >
              {t(a.label)}
            </Button>
          ))}
        </Stack>
        {send.isError && <ErrorAlert error={send.error} sx={{ mt: 1 }} />}

        <Divider sx={{ my: 2 }} />
        <Stack direction="row" spacing={1} sx={{ mb: 1, alignItems: 'center' }}>
          <Typography variant="subtitle2" sx={{ flexGrow: 1 }}>
            {t('辅助定位明细（最近一次基站 / WiFi 扫描）')}
          </Typography>
          <Button
            size="small"
            variant="outlined"
            startIcon={<RadarIcon />}
            disabled={locate.isPending || (locinfo.data ?? []).length === 0}
            onClick={() => { setLocateMsg(null); locate.mutate() }}
          >
            {locate.isPending ? t('定位中…') : t('基站/WiFi 定位')}
          </Button>
        </Stack>
        {locate.isError && <ErrorAlert error={locate.error} onRetry={() => { locate.mutate() }} sx={{ mb: 1 }} />}
        {locateMsg && !locate.isError && (
          <Typography variant="body2" color="success.main" sx={{ mb: 1 }}>
            {locateMsg}
          </Typography>
        )}
        {(locinfo.data ?? []).length === 0 ? (
          <Typography variant="body2" color="text.secondary">
            {t('暂无明细。点击上方「基站定位」或「WiFi 扫描」后，设备上报即会显示。')}
          </Typography>
        ) : (
          (locinfo.data ?? []).map((info) => <LocinfoView key={info.src} info={info} />)
        )}

        <Divider sx={{ my: 2 }} />
        <Typography variant="subtitle2" sx={{ mb: 1 }}>
          {t('基站/WiFi 定位记录')}
        </Typography>
        <List dense disablePadding>
          {(lbsHist.data ?? []).map((l) => (
            <ListItem key={l.id} disableGutters
              secondaryAction={<Chip size="small" label={l.src === 'wifi' ? 'WiFi' : t('基站')} />}
            >
              <ListItemText
                primary={
                  l.ok && l.lat != null && l.lon != null
                    ? `${l.lat.toFixed(5)}, ${l.lon.toFixed(5)} · ±${String(l.radius ?? '?')} m`
                    : `${t('失败')}：${orDash(l.err)}`
                }
                secondary={dayjs(l.created_at).format('MM-DD HH:mm:ss')}
                slotProps={{ primary: { color: l.ok ? 'text.primary' : 'error', variant: 'body2' } }}
              />
            </ListItem>
          ))}
          {(lbsHist.data ?? []).length === 0 && (
            <Typography variant="body2" color="text.secondary">{t('暂无定位记录。在实时地图点设备气泡里的「基站/WiFi 定位」即可生成。')}</Typography>
          )}
        </List>

        <Divider sx={{ my: 2 }} />
        <Typography variant="subtitle2" sx={{ mb: 1 }}>
          {t('下发历史（是否被设备确认）')}
        </Typography>
        <List dense>
          {(history.data ?? []).map((h) => (
            <ListItem
              key={h.id}
              disableGutters
              secondaryAction={
                h.status === 'confirmed' ? (
                  <Chip size="small" color="success" label={t('已确认')} />
                ) : (
                  <Chip size="small" color="warning" label={t('待确认')} />
                )
              }
            >
              <ListItemText primary={fmtPush(h.payload) === '(空)' ? t('(空)') : fmtPush(h.payload)} secondary={dayjs(h.pushed_at).format('MM-DD HH:mm:ss')} />
            </ListItem>
          ))}
          {(history.data ?? []).length === 0 && <Typography variant="body2" color="text.secondary">{t('暂无下发记录')}</Typography>}
        </List>

        <Typography variant="subtitle2" sx={{ mt: 1, mb: 1 }}>
          {t('命令历史（点击查看返回值）')}
        </Typography>
        <List dense disablePadding>
          {(commands.data ?? []).map((c) => (
            <Box key={c.id}>
              <ListItemButton
                sx={{ px: 0 }}
                onClick={() => { setExpandedCmd(expandedCmd === c.id ? null : c.id) }}
              >
                <ListItemText primary={c.cmd} secondary={dayjs(c.sent_at).format('MM-DD HH:mm:ss')} />
                {c.status === 'acked' ? (
                  <Chip size="small" color="success" label={t('已确认')} />
                ) : c.status === 'failed' ? (
                  <Chip size="small" color="error" label={t('失败')} />
                ) : c.status === 'timeout' ? (
                  <Chip size="small" label={t('超时未响应')} />
                ) : (
                  <Chip size="small" color="warning" label={t('已下发')} />
                )}
              </ListItemButton>
              <Collapse in={expandedCmd === c.id} unmountOnExit>
                <Box sx={{ mb: 1 }}>
                  {c.ack_payload ? (
                    <CmdResult cmd={c.cmd} payload={c.ack_payload} />
                  ) : (
                    <Typography variant="body2" color="text.secondary" sx={{ p: 1 }}>
                      {t('设备暂无返回内容')}
                    </Typography>
                  )}
                </Box>
              </Collapse>
            </Box>
          ))}
          {(commands.data ?? []).length === 0 && <Typography variant="body2" color="text.secondary">{t('暂无命令记录')}</Typography>}
        </List>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('关闭')}</Button>
      </DialogActions>
    </Dialog>
  )
}

function GroupsDialog(props: { isSuper: boolean; tenants: TenantOpt[]; onClose: () => void }) {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const t = useT()
  const groups = useQuery({ queryKey: ['groups'], queryFn: () => api.listGroups() })
  const [name, setName] = useState('')
  const [tenantId, setTenantId] = useState('')
  const [parentId, setParentId] = useState('')
  const [editing, setEditing] = useState<{ id: string; name: string; parent: string } | null>(null)

  const list = groups.data ?? []
  const nameById = new Map(list.map((g) => [g.id, g.name]))

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['groups'] })
  }
  const create = useMutation({
    mutationFn: () => api.createGroup(name, props.isSuper ? tenantId : undefined, parentId || undefined),
    onSuccess: () => { setName(''); setParentId(''); invalidate() },
  })
  const rename = useMutation({
    mutationFn: (v: { id: string; name: string; parent: string }) =>
      api.updateGroup(v.id, { name: v.name, parent_id: v.parent === '' ? null : v.parent }),
    onSuccess: () => { setEditing(null); invalidate() },
  })
  const del = useMutation({ mutationFn: (id: string) => api.deleteGroup(id), onSuccess: invalidate })

  const canCreate = name !== '' && (!props.isSuper || tenantId !== '')

  return (
    <Dialog open onClose={props.onClose} fullWidth>
      <DialogTitle>{t('设备分组')}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          <Stack direction="row" spacing={1}>
            {props.isSuper && (
              <FormControl size="small" sx={{ minWidth: 140 }}>
                <InputLabel id="gt-label">{t('租户')}</InputLabel>
                <Select labelId="gt-label" label={t('租户')} value={tenantId} onChange={(e) => { setTenantId(e.target.value) }}>
                  {props.tenants.map((tn) => (
                    <MenuItem key={tn.id} value={tn.id}>{tn.name}</MenuItem>
                  ))}
                </Select>
              </FormControl>
            )}
            <TextField label={t('新分组名称')} size="small" value={name} onChange={(e) => { setName(e.target.value) }} sx={{ flex: 1 }} />
            <FormControl size="small" sx={{ minWidth: 120 }}>
              <InputLabel id="gp-label">{t('上级')}</InputLabel>
              <Select labelId="gp-label" label={t('上级')} value={parentId} onChange={(e) => { setParentId(e.target.value) }}>
                <MenuItem value="">{t('（顶级）')}</MenuItem>
                {list.map((g) => (<MenuItem key={g.id} value={g.id}>{g.name}</MenuItem>))}
              </Select>
            </FormControl>
            <Button variant="contained" disabled={!canCreate || create.isPending} onClick={() => { create.mutate() }}>
              {t('添加')}
            </Button>
          </Stack>
          <List dense>
            {list.map((g: Group) =>
              editing?.id === g.id ? (
                <ListItem key={g.id} disableGutters>
                  <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1} sx={{ width: '100%', alignItems: 'center' }}>
                    <TextField size="small" value={editing.name} sx={{ flex: 1 }}
                      onChange={(e) => { setEditing({ ...editing, name: e.target.value }) }} />
                    <FormControl size="small" sx={{ minWidth: 120 }}>
                      <InputLabel id={`ep-${g.id}`}>{t('上级')}</InputLabel>
                      <Select labelId={`ep-${g.id}`} label={t('上级')} value={editing.parent}
                        onChange={(e) => { setEditing({ ...editing, parent: e.target.value }) }}>
                        <MenuItem value="">{t('（顶级）')}</MenuItem>
                        {list.filter((o) => o.id !== g.id).map((o) => (<MenuItem key={o.id} value={o.id}>{o.name}</MenuItem>))}
                      </Select>
                    </FormControl>
                    <Button size="small" variant="contained" disabled={rename.isPending}
                      onClick={() => { rename.mutate(editing) }}>{t('保存')}</Button>
                    <Button size="small" onClick={() => { setEditing(null) }}>{t('取消')}</Button>
                  </Stack>
                </ListItem>
              ) : (
                <ListItem
                  key={g.id}
                  secondaryAction={
                    <Stack direction="row" spacing={0.5}>
                      <IconButton size="small" onClick={() => { setEditing({ id: g.id, name: g.name, parent: g.parent_id ?? '' }) }}>
                        <EditIcon fontSize="small" />
                      </IconButton>
                      <IconButton
                        size="small"
                        color="error"
                        onClick={() => {
                          void confirm({
                            title: t('删除分组'),
                            message: `${t('确定删除分组')}「${g.name}」${t('吗？组内设备会变为未分组。')}`,
                            confirmText: t('删除'),
                            danger: true,
                          }).then((ok) => { if (ok) del.mutate(g.id) })
                        }}
                      >
                        <DeleteIcon fontSize="small" />
                      </IconButton>
                    </Stack>
                  }
                >
                  <ListItemText
                    primary={(g.parent_id !== undefined && g.parent_id !== '' ? '↳ ' : '') + g.name}
                    secondary={
                      `${String(g.device_count)} ${t('台设备')}` +
                      (g.parent_id !== undefined && g.parent_id !== ''
                        ? ` · ${t('上级')}：${nameById.get(g.parent_id) ?? '—'}`
                        : '')
                    }
                  />
                </ListItem>
              ),
            )}
          </List>
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('关闭')}</Button>
      </DialogActions>
    </Dialog>
  )
}
