import AddIcon from '@mui/icons-material/Add'
import DeleteIcon from '@mui/icons-material/Delete'
import UpgradeIcon from '@mui/icons-material/Upgrade'
import {
  Alert as MuiAlert,
  Box,
  Button,
  Checkbox,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormControlLabel,
  IconButton,
  InputLabel,
  Link,
  Slider,
  MenuItem,
  Select,
  Snackbar,
  Stack,
  Tab,
  Tabs,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material'
import { DataGrid, type GridColDef } from '@mui/x-data-grid'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import dayjs from 'dayjs'
import { useMemo, useState } from 'react'
import { api } from '../api/client'
import type { DeviceUpgrade, FirmwareRelease } from '../api/types'
import ErrorAlert from '../components/ErrorAlert'
import { useConfirm } from '../components/ConfirmProvider'
import { useT } from '../lib/i18n'
import { useAuth } from '../store/auth'

// versionCmp: -1 (a<b) / 0 / 1 (a>b), dotted-numeric with string fallback.
function versionCmp(a: string, b: string): number {
  const as = a.split('.')
  const bs = b.split('.')
  const n = Math.max(as.length, bs.length)
  for (let i = 0; i < n; i++) {
    const ai = Number.parseInt(as[i] ?? '0', 10) || 0
    const bi = Number.parseInt(bs[i] ?? '0', 10) || 0
    if (ai !== bi) return ai < bi ? -1 : 1
  }
  return a === b ? 0 : a < b ? -1 : 1
}

// otaProgressText: 从 ota 回执(ack_payload JSON)提取进度短语，用于"升级中"实时展示。
function otaProgressText(raw?: string): string {
  if (raw == null || raw === '') return ''
  let p: { stage?: string; pct?: number }
  try {
    p = JSON.parse(raw) as { stage?: string; pct?: number }
  } catch {
    return ''
  }
  switch (p.stage) {
    case 'dl':
      return typeof p.pct === 'number' ? `下载 ${String(p.pct)}%` : '下载中'
    case 'cap':
      return '检查空间'
    case 'begin':
    case 'queued':
      return '准备中'
    case 'upgrade':
      return '应用中'
    case 'rebooting':
      return '重启中'
    default:
      return ''
  }
}

// isUpgradingRow: 该设备是否正处于升级过程中（用于把刷新间隔调快）。
function isUpgradingRow(r: DeviceUpgrade): boolean {
  const st = r.ota_status ?? ''
  const tgt = r.ota_target ?? ''
  const cur = r.current_version ?? ''
  const recent = r.ota_sent_at != null && dayjs().diff(dayjs(r.ota_sent_at), 'minute') < 30
  const caughtUp = tgt !== '' && cur !== '' && versionCmp(cur, tgt) >= 0
  return tgt !== '' && !caughtUp && (st === 'sent' || st === 'acked') && recent
}

type ChipColor = 'default' | 'success' | 'warning' | 'info' | 'error'

interface UpgDialog {
  mode: 'single' | 'batch'
  ids: string[]
  current: string // only meaningful for single
  model: string // device model (single); restricts target versions to the same model
}

export default function Firmware() {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const t = useT()
  const isSuper = useAuth((s) => s.user?.role === 'superadmin')

  const [tab, setTab] = useState(0)
  // Poll every 2.5s while any device is mid-upgrade (live progress), otherwise 15s.
  const devices = useQuery({
    queryKey: ['upgrade-devices'],
    queryFn: () => api.deviceUpgrades(),
    refetchInterval: (q) => (q.state.data?.some(isUpgradingRow) === true ? 2500 : 15000),
  })
  const releases = useQuery({ queryKey: ['firmware-releases'], queryFn: () => api.firmwareReleases() })

  const [sel, setSel] = useState<Set<string>>(new Set())
  const [dlg, setDlg] = useState<UpgDialog | null>(null)
  const [target, setTarget] = useState('')
  const [percent, setPercent] = useState(100) // gray-release rollout percentage (batch)
  const [rollback, setRollback] = useState(false) // allow downgrade
  const [relForm, setRelForm] = useState<{ version: string; model: string; url: string; md5: string; note: string } | null>(null)
  const [toast, setToast] = useState<{ msg: string; ok: boolean } | null>(null)

  const rels = useMemo(() => releases.data ?? [], [releases.data])
  // Latest registered version PER MODEL. Cross-model upgrades are forbidden (a 307A
  // build bricks a 307C), so eligibility is computed only against same-model releases.
  const latestForModel = useMemo(() => {
    const byModel = new Map<string, string>()
    for (const r of rels) {
      const m = r.model ?? ''
      if (m === '') continue
      const cur = byModel.get(m) ?? ''
      if (cur === '' || versionCmp(r.version, cur) > 0) byModel.set(m, r.version)
    }
    return (model: string) => (model === '' ? '' : (byModel.get(model) ?? ''))
  }, [rels])

  const invalidateDevices = () => { void qc.invalidateQueries({ queryKey: ['upgrade-devices'] }) }
  const invalidateReleases = () => { void qc.invalidateQueries({ queryKey: ['firmware-releases'] }) }

  // Derived per-device upgrade status.
  const statusOf = (row: DeviceUpgrade): { label: string; color: ChipColor; canUp: boolean } => {
    const cur = row.current_version ?? ''
    const tgt = row.ota_target ?? ''
    const st = row.ota_status ?? ''
    const caughtUp = tgt !== '' && cur !== '' && versionCmp(cur, tgt) >= 0
    const recent = row.ota_sent_at != null && dayjs().diff(dayjs(row.ota_sent_at), 'minute') < 30
    if (tgt !== '' && !caughtUp) {
      if (st === 'failed') return { label: `${t('升级失败')}（${tgt}）`, color: 'error', canUp: true }
      if (st === 'timeout') return { label: `${t('升级超时')}（${tgt}）`, color: 'warning', canUp: true }
      if ((st === 'sent' || st === 'acked') && recent) {
        const prog = otaProgressText(row.ota_progress)
        return { label: `${t('升级中')} → ${tgt}${prog !== '' ? ` · ${prog}` : ''}`, color: 'info', canUp: false }
      }
    }
    const model = row.model ?? ''
    if (model === '') return { label: t('未设型号'), color: 'default', canUp: false }
    const latest = latestForModel(model)
    if (cur === '') return { label: t('未知版本'), color: 'default', canUp: latest !== '' }
    if (latest !== '' && versionCmp(latest, cur) > 0) return { label: `${t('可升级')} → ${latest}`, color: 'warning', canUp: true }
    return { label: t('已是最新'), color: 'success', canUp: false }
  }

  const push = useMutation({
    mutationFn: async (v: { mode: 'single' | 'batch'; ids: string[]; version: string }) => {
      if (v.mode === 'single') {
        await api.otaDevice(v.ids[0] ?? '', v.version)
        return { ok: 1, fail: 0 }
      }
      const res = await api.otaBatch(v.version, v.ids, { percent, allow_downgrade: rollback })
      const ok = res.results.filter((x) => x.ok).length
      return { ok, fail: res.results.length - ok }
    },
    onSuccess: (r) => {
      setDlg(null)
      setSel(new Set())
      setToast({ msg: `${t('已下发升级')}: ${t('成功')} ${String(r.ok)}${r.fail > 0 ? `, ${t('跳过/失败')} ${String(r.fail)}` : ''}`, ok: true })
      invalidateDevices()
    },
    onError: (e: Error) => { setToast({ msg: e.message, ok: false }) },
  })

  const createRel = useMutation({
    mutationFn: (b: { version: string; model: string; url: string; md5: string; note: string }) => api.createFirmwareRelease(b),
    onSuccess: () => { setRelForm(null); invalidateReleases() },
  })
  const delRel = useMutation({
    mutationFn: (id: string) => api.deleteFirmwareRelease(id),
    onSuccess: invalidateReleases,
  })
  const setModel = useMutation({
    mutationFn: (v: { id: string; model: string }) => api.setDeviceModel(v.id, v.model),
    onSuccess: () => { invalidateDevices(); setToast({ msg: t('型号已设置'), ok: true }) },
    onError: (e: Error) => { setToast({ msg: e.message, ok: false }) },
  })
  const askSetModel = (d: DeviceUpgrade) => {
    const m = window.prompt(`${t('设置设备型号')}（如 ML307A-GSLN / ML307C-GC）`, d.model ?? '')
    if (m !== null && m.trim() !== '') setModel.mutate({ id: d.id, model: m.trim() })
  }

  // Target-version options for the upgrade dialog: for a single device, only versions
  // newer than its current; for a batch, all versions (server skips downgrades).
  // Not useMemo: the field name dlg.current trips React Compiler's ref-access check
  // under preserve-manual-memoization; the compiler auto-memoizes this plain value.
  const computeTargets = (): FirmwareRelease[] => {
    const sorted = [...rels].sort((a, b) => versionCmp(b.version, a.version))
    if (dlg === null) return sorted
    if (dlg.mode === 'single') {
      // Only same-model releases newer than the device's current version.
      const dm = dlg.model
      const dc = dlg.current
      let opts = dm !== '' ? sorted.filter((r) => (r.model ?? '') === dm) : sorted
      if (dc !== '') opts = opts.filter((r) => versionCmp(r.version, dc) > 0)
      return opts
    }
    return sorted // batch may span models; server rejects per-device mismatches
  }
  const targetOptions = computeTargets()

  const rows = devices.data ?? []
  const allSelected = rows.length > 0 && rows.every((d) => sel.has(d.id))
  const someSelected = rows.some((d) => sel.has(d.id))

  const toggleAll = () => {
    setSel(allSelected ? new Set() : new Set(rows.map((d) => d.id)))
  }
  const toggleOne = (id: string) => {
    setSel((prev) => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }

  const openUpgrade = (d: DeviceUpgrade) => {
    setTarget('')
    setDlg({ mode: 'single', ids: [d.id], current: d.current_version ?? '', model: d.model ?? '' })
  }
  const openBatch = () => {
    setTarget('')
    setPercent(100)
    setRollback(false)
    setDlg({ mode: 'batch', ids: [...sel], current: '', model: '' })
  }
  const askDeleteRel = (rel: FirmwareRelease) => {
    void confirm({ title: t('删除版本'), message: `${t('确定删除版本')} ${rel.version}${t('？（不影响已升级设备）')}`, danger: true, confirmText: t('删除') }).then((ok) => {
      if (ok) delRel.mutate(rel.id)
    })
  }

  const deviceCols: GridColDef<DeviceUpgrade>[] = [
    {
      field: 'sel',
      headerName: '',
      width: 48,
      sortable: false,
      renderHeader: () => (
        <Checkbox size="small" checked={allSelected} indeterminate={!allSelected && someSelected} onChange={toggleAll} />
      ),
      renderCell: (p) => (
        <Checkbox size="small" checked={sel.has(p.row.id)} onChange={() => { toggleOne(p.row.id) }} />
      ),
    },
    { field: 'name', headerName: t('设备'), flex: 1, minWidth: 120 },
    { field: 'sn', headerName: 'SN', width: 150 },
    {
      field: 'model', headerName: t('型号'), width: 132, sortable: false,
      renderCell: (p) => (p.row.model !== undefined && p.row.model !== ''
        ? <Chip size="small" variant="outlined" label={p.row.model} onClick={() => { askSetModel(p.row) }} />
        : <Button size="small" color="warning" onClick={() => { askSetModel(p.row) }}>{t('设置型号')}</Button>),
    },
    { field: 'current_version', headerName: t('当前版本'), width: 110, renderCell: (p) => (p.row.current_version !== undefined && p.row.current_version !== '' ? p.row.current_version : '—') },
    {
      field: 'online',
      headerName: t('在线状态'),
      width: 160,
      renderCell: (p) =>
        p.row.online ? (
          <Chip size="small" color="success" label={t('在线')} />
        ) : (
          <Tooltip title={p.row.last_seen_at != null ? `${t('上次在线')} ${dayjs(p.row.last_seen_at).format('YYYY-MM-DD HH:mm')}` : t('从未上线')}>
            <Chip size="small" label={p.row.last_seen_at != null ? `${t('离线')} · ${dayjs(p.row.last_seen_at).format('MM-DD HH:mm')}` : t('离线')} />
          </Tooltip>
        ),
    },
    {
      field: 'status',
      headerName: t('升级状态'),
      flex: 1,
      minWidth: 150,
      sortable: false,
      renderCell: (p) => {
        const st = statusOf(p.row)
        return <Chip size="small" color={st.color} label={st.label} variant={st.color === 'success' ? 'filled' : 'outlined'} />
      },
    },
    {
      field: 'actions',
      headerName: t('操作'),
      width: 96,
      sortable: false,
      renderCell: (p) => (
        <Button size="small" startIcon={<UpgradeIcon />} disabled={!statusOf(p.row).canUp || rels.length === 0}
          onClick={() => { openUpgrade(p.row) }}>
          {t('升级')}
        </Button>
      ),
    },
  ]

  const relCols: GridColDef<FirmwareRelease>[] = [
    { field: 'version', headerName: t('版本号'), width: 110 },
    { field: 'model', headerName: t('型号'), width: 130, renderCell: (p) => (p.row.model !== undefined && p.row.model !== '' ? p.row.model : '—') },
    { field: 'url', headerName: t('下载地址'), flex: 1.5, minWidth: 200, renderCell: (p) => <Link href={p.row.url} target="_blank" rel="noreferrer" sx={{ fontSize: 13 }}>{p.row.url}</Link> },
    { field: 'md5', headerName: t('校验码(MD5)'), width: 150, renderCell: (p) => p.row.md5 ?? '—' },
    { field: 'note', headerName: t('备注'), flex: 1, minWidth: 120, renderCell: (p) => p.row.note ?? '—' },
    { field: 'created_by', headerName: t('上传人'), width: 130, renderCell: (p) => p.row.created_by ?? '—' },
    { field: 'created_at', headerName: t('上传时间'), width: 160, renderCell: (p) => dayjs(p.row.created_at).format('YYYY-MM-DD HH:mm') },
    {
      field: 'actions', headerName: t('操作'), width: 70, sortable: false,
      renderCell: (p) => (
        <IconButton size="small" color="error" onClick={() => { askDeleteRel(p.row) }}><DeleteIcon fontSize="small" /></IconButton>
      ),
    },
  ]

  return (
    <Box sx={{ p: 2, height: '100%', display: 'flex', flexDirection: 'column' }}>
      <Typography variant="h6" sx={{ mb: 1 }}>{t('系统升级')}</Typography>
      <Tabs value={tab} onChange={(_, v: number) => { setTab(v) }} sx={{ mb: 2 }}>
        <Tab label={t('设备升级')} />
        {isSuper && <Tab label={t('版本管理')} />}
      </Tabs>

      {tab === 0 && (
        <Box sx={{ flexGrow: 1, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
          <Stack direction="row" spacing={2} sx={{ mb: 1, alignItems: 'center' }}>
            <Typography variant="body2" color="text.secondary" sx={{ flexGrow: 1 }}>
              {t('升级只能选择比设备当前更新的版本；下发后设备自动下载并多次重启，数分钟后以新版本上线。')}
            </Typography>
            <Button variant="contained" startIcon={<UpgradeIcon />} disabled={sel.size === 0 || rels.length === 0} onClick={openBatch}>
              {t('批量升级')}（{sel.size}）
            </Button>
          </Stack>
          <Box sx={{ flexGrow: 1, minHeight: 320 }}>
            <DataGrid rows={rows} columns={deviceCols} getRowId={(r) => r.id} loading={devices.isLoading}
              disableRowSelectionOnClick initialState={{ pagination: { paginationModel: { pageSize: 50, page: 0 } } }}
              pageSizeOptions={[25, 50, 100]} />
          </Box>
        </Box>
      )}

      {tab === 1 && isSuper && (
        <Box sx={{ flexGrow: 1, display: 'flex', flexDirection: 'column', minHeight: 0 }}>
          <Stack direction="row" spacing={2} sx={{ mb: 1, alignItems: 'center' }}>
            <Typography variant="body2" color="text.secondary" sx={{ flexGrow: 1 }}>
              {t('先把升级包上传到你的服务器/CDN，再在此登记版本（版本号 / 完整下载地址 / 校验码 / 备注）。设备收到升级指令后按该地址下载。')}
            </Typography>
            <Button variant="contained" startIcon={<AddIcon />} onClick={() => { setRelForm({ version: '', model: '', url: '', md5: '', note: '' }) }}>
              {t('新增版本')}
            </Button>
          </Stack>
          <Box sx={{ flexGrow: 1, minHeight: 320 }}>
            <DataGrid rows={rels} columns={relCols} getRowId={(r) => r.id} loading={releases.isLoading}
              disableRowSelectionOnClick initialState={{ pagination: { paginationModel: { pageSize: 25, page: 0 } } }}
              pageSizeOptions={[25, 50, 100]} />
          </Box>
        </Box>
      )}

      {/* Upgrade dialog */}
      <Dialog open={dlg !== null} onClose={() => { setDlg(null) }} fullWidth maxWidth="xs">
        {dlg !== null && (
          <>
            <DialogTitle>{dlg.mode === 'single' ? t('升级设备') : `${t('批量升级')} ${String(dlg.ids.length)} ${t('台设备')}`}</DialogTitle>
            <DialogContent>
              <Stack spacing={2} sx={{ mt: 1 }}>
                {dlg.mode === 'single' && dlg.current !== '' && (
                  <Typography variant="body2" color="text.secondary">{t('当前版本')}：{dlg.current}</Typography>
                )}
                {targetOptions.length === 0 ? (
                  <MuiAlert severity="info">{t('没有可升级到的更新版本。')}</MuiAlert>
                ) : (
                  <FormControl size="small" fullWidth>
                    <InputLabel id="tgt-label">{t('升级到版本')}</InputLabel>
                    <Select labelId="tgt-label" label={t('升级到版本')} value={target} onChange={(e) => { setTarget(e.target.value) }}>
                      {targetOptions.map((r) => (
                        <MenuItem key={r.id} value={r.version}>
                          {r.version}{r.note !== undefined && r.note !== '' ? ` · ${r.note}` : ''}
                        </MenuItem>
                      ))}
                    </Select>
                  </FormControl>
                )}
                {dlg.mode === 'batch' && (
                  <>
                    <Box>
                      <Typography variant="caption" color="text.secondary">
                        {t('灰度发布：先对部分设备下发')} · {percent}%（{Math.max(1, Math.ceil((dlg.ids.length * percent) / 100))} / {dlg.ids.length}）
                      </Typography>
                      <Slider size="small" min={10} max={100} step={10} value={percent}
                        onChange={(_, v: number | number[]) => { setPercent(Array.isArray(v) ? (v[0] ?? 100) : v) }} />
                    </Box>
                    <FormControlLabel
                      control={<Checkbox size="small" checked={rollback} onChange={(e) => { setRollback(e.target.checked) }} />}
                      label={t('允许降级/回滚到更旧版本')}
                    />
                    {!rollback && (
                      <Typography variant="caption" color="text.secondary">{t('版本相同或更旧的设备将自动跳过。')}</Typography>
                    )}
                  </>
                )}
                {push.error ? <ErrorAlert error={push.error} /> : null}
              </Stack>
            </DialogContent>
            <DialogActions>
              <Button onClick={() => { setDlg(null) }}>{t('取消')}</Button>
              <Button variant="contained" disabled={target === '' || push.isPending}
                onClick={() => { push.mutate({ mode: dlg.mode, ids: dlg.ids, version: target }) }}>
                {t('下发升级')}
              </Button>
            </DialogActions>
          </>
        )}
      </Dialog>

      {/* New release dialog */}
      <Dialog open={relForm !== null} onClose={() => { setRelForm(null) }} fullWidth maxWidth="sm">
        {relForm !== null && (
          <>
            <DialogTitle>{t('新增固件版本')}</DialogTitle>
            <DialogContent>
              <Stack spacing={2} sx={{ mt: 1 }}>
                <TextField label={t('版本号')} value={relForm.version} size="small" fullWidth
                  onChange={(e) => { setRelForm({ ...relForm, version: e.target.value }) }} placeholder="1.0.1" />
                <TextField label={t('型号（必填，防跨型号误刷）')} value={relForm.model} size="small" fullWidth required
                  onChange={(e) => { setRelForm({ ...relForm, model: e.target.value }) }} placeholder="ML307A-GSLN" />
                <TextField label={t('下载地址（完整 URL）')} value={relForm.url} size="small" fullWidth
                  onChange={(e) => { setRelForm({ ...relForm, url: e.target.value }) }}
                  placeholder="https://example.com/fw/system_patch_1.0.1.bin" />
                <TextField label={t('校验码 MD5（可选）')} value={relForm.md5} size="small" fullWidth
                  onChange={(e) => { setRelForm({ ...relForm, md5: e.target.value }) }} />
                <TextField label={t('备注（可选）')} value={relForm.note} size="small" fullWidth multiline minRows={2}
                  onChange={(e) => { setRelForm({ ...relForm, note: e.target.value }) }} />
                {createRel.error ? <ErrorAlert error={createRel.error} /> : null}
              </Stack>
            </DialogContent>
            <DialogActions>
              <Button onClick={() => { setRelForm(null) }}>{t('取消')}</Button>
              <Button variant="contained" disabled={relForm.version === '' || relForm.model === '' || relForm.url === '' || createRel.isPending}
                onClick={() => { createRel.mutate(relForm) }}>{t('登记')}</Button>
            </DialogActions>
          </>
        )}
      </Dialog>

      <Snackbar open={toast !== null} autoHideDuration={6000} onClose={() => { setToast(null) }}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}>
        <MuiAlert severity={toast?.ok ? 'success' : 'error'} variant="filled" onClose={() => { setToast(null) }}>
          {toast?.msg ?? ''}
        </MuiAlert>
      </Snackbar>
    </Box>
  )
}
