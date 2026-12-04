import DoneIcon from '@mui/icons-material/Done'
import DoneAllIcon from '@mui/icons-material/DoneAll'
import EditNoteIcon from '@mui/icons-material/EditNote'
import NotificationsOffIcon from '@mui/icons-material/NotificationsOff'
import PersonAddAlt1Icon from '@mui/icons-material/PersonAddAlt1'
import {
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  IconButton,
  Menu,
  MenuItem,
  Stack,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material'
import { DataGrid, type GridColDef } from '@mui/x-data-grid'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import dayjs from 'dayjs'
import { useEffect, useState } from 'react'
import { api } from '../api/client'
import type { Alert } from '../api/types'
import { useConfirm } from '../components/ConfirmProvider'
import { useT } from '../lib/i18n'
import { useAlerts } from '../store/alerts'
import { useAuth } from '../store/auth'

const TYPE_LABEL: Record<string, string> = {
  geofence_enter: '进入围栏',
  geofence_exit: '离开围栏',
  movement: '移动报警（防盗）',
  low_battery: '低电量',
  offline: '设备离线',
}

export default function Alerts() {
  const qc = useQueryClient()
  const t = useT()
  const confirm = useConfirm()
  const canWrite = useAuth((s) => s.user?.role) !== 'viewer'
  const clearUnread = useAlerts((s) => s.clearUnread)
  const setUnread = useAlerts((s) => s.setUnread)
  const toastMsg = useAlerts((s) => s.toast)

  const alerts = useQuery({ queryKey: ['alerts'], queryFn: () => api.listAlerts(200), refetchInterval: 10000 })
  const [noteFor, setNoteFor] = useState<{ id: number; text: string } | null>(null)
  const [snoozeAnchor, setSnoozeAnchor] = useState<{ el: HTMLElement; id: number } | null>(null)

  useEffect(() => {
    clearUnread()
  }, [clearUnread])

  // a new live alert (toast changes) refreshes the list
  useEffect(() => {
    void qc.invalidateQueries({ queryKey: ['alerts'] })
  }, [toastMsg, qc])

  const refresh = () => { void qc.invalidateQueries({ queryKey: ['alerts'] }) }
  const openCount = (alerts.data ?? []).filter((a) => a.state === 'open').length
  const ack = useMutation({ mutationFn: (id: number) => api.ackAlert(id), onSuccess: refresh })
  const ackAll = useMutation({
    mutationFn: () => api.ackAllAlerts(),
    onSuccess: () => {
      refresh()
      // the bell badge counts open alerts tenant-wide — resync it after the bulk ack
      void api.alertsCount().then((r) => { setUnread(r.open) }).catch(() => undefined)
    },
  })
  const patch = useMutation({
    mutationFn: (v: { id: number; body: { note?: string; snooze_min?: number; assign_self?: boolean } }) =>
      api.patchAlert(v.id, v.body),
    onSuccess: () => { setNoteFor(null); setSnoozeAnchor(null); refresh() },
  })

  const columns: GridColDef<Alert>[] = [
    { field: 'ts', headerName: t('时间'), width: 150, renderCell: (p) => dayjs(p.row.ts).format('MM-DD HH:mm:ss') },
    { field: 'device_name', headerName: t('设备'), flex: 1, minWidth: 110 },
    { field: 'type', headerName: t('类型'), width: 120, renderCell: (p) => t(TYPE_LABEL[p.row.type] ?? p.row.type) },
    { field: 'geofence', headerName: t('围栏'), width: 120, renderCell: (p) => p.row.geofence ?? '—' },
    { field: 'assignee', headerName: t('处理人'), width: 120, renderCell: (p) => p.row.assignee ?? '—' },
    {
      field: 'note',
      headerName: t('备注'),
      flex: 1,
      minWidth: 100,
      renderCell: (p) => (p.row.note !== undefined && p.row.note !== '' ? <Tooltip title={p.row.note}><span>{p.row.note}</span></Tooltip> : '—'),
    },
    {
      field: 'state',
      headerName: t('状态'),
      width: 110,
      renderCell: (p) => {
        const snoozed = p.row.snooze_until !== undefined && dayjs(p.row.snooze_until).isAfter(dayjs())
        if (snoozed) return <Chip size="small" color="default" label={t('免打扰中')} />
        return p.row.state === 'open'
          ? <Chip size="small" color="warning" label={t('未处理')} />
          : <Chip size="small" label={t('已确认')} />
      },
    },
    {
      field: 'actions',
      headerName: t('操作'),
      width: 160,
      sortable: false,
      renderCell: (p) => (
        <Stack direction="row" spacing={0.25}>
          <Tooltip title={t('认领')}>
            <IconButton size="small" onClick={() => { patch.mutate({ id: p.row.id, body: { assign_self: true } }) }}>
              <PersonAddAlt1Icon fontSize="small" />
            </IconButton>
          </Tooltip>
          <Tooltip title={t('备注')}>
            <IconButton size="small" onClick={() => { setNoteFor({ id: p.row.id, text: p.row.note ?? '' }) }}>
              <EditNoteIcon fontSize="small" />
            </IconButton>
          </Tooltip>
          <Tooltip title={t('免打扰')}>
            <IconButton size="small" onClick={(e) => { setSnoozeAnchor({ el: e.currentTarget, id: p.row.id }) }}>
              <NotificationsOffIcon fontSize="small" />
            </IconButton>
          </Tooltip>
          {p.row.state === 'open' && (
            <Tooltip title={t('标记已处理')}>
              <IconButton size="small" color="primary" onClick={() => { ack.mutate(p.row.id) }}>
                <DoneIcon fontSize="small" />
              </IconButton>
            </Tooltip>
          )}
        </Stack>
      ),
    },
  ]

  return (
    <Box sx={{ p: 2, height: '100%', display: 'flex', flexDirection: 'column' }}>
      <Stack direction="row" spacing={1} sx={{ mb: 2, alignItems: 'center' }}>
        <Typography variant="h6">{t('告警中心')}</Typography>
        <Box sx={{ flexGrow: 1 }} />
        {canWrite && (
          <Button
            size="small"
            variant="outlined"
            startIcon={<DoneAllIcon />}
            disabled={openCount === 0 || ackAll.isPending}
            onClick={() => {
              void confirm({
                title: t('全部标记已处理'),
                message: `${t('共有')} ${String(openCount)} ${t('条未处理告警，确定全部标记为已处理？')}`,
                confirmText: t('标记已处理'),
              }).then((ok) => { if (ok) ackAll.mutate() })
            }}
          >
            {t('全部标记已处理')}
          </Button>
        )}
      </Stack>
      <Box sx={{ flexGrow: 1 }}>
        <DataGrid
          rows={alerts.data ?? []}
          columns={columns}
          getRowId={(r) => r.id}
          loading={alerts.isLoading}
          disableRowSelectionOnClick
          initialState={{ pagination: { paginationModel: { pageSize: 25, page: 0 } } }}
          pageSizeOptions={[25, 50, 100]}
        />
      </Box>

      <Menu open={snoozeAnchor !== null} anchorEl={snoozeAnchor?.el} onClose={() => { setSnoozeAnchor(null) }}>
        {([['1 小时', 60], ['8 小时', 480], ['24 小时', 1440], ['取消免打扰', 0]] as [string, number][]).map(([lbl, mins]) => (
          <MenuItem key={mins} onClick={() => { if (snoozeAnchor) patch.mutate({ id: snoozeAnchor.id, body: { snooze_min: mins } }) }}>
            {t(lbl)}
          </MenuItem>
        ))}
      </Menu>

      <Dialog open={noteFor !== null} onClose={() => { setNoteFor(null) }} fullWidth maxWidth="xs">
        {noteFor !== null && (
          <>
            <DialogTitle>{t('备注')}</DialogTitle>
            <DialogContent>
              <TextField autoFocus fullWidth multiline minRows={3} size="small" sx={{ mt: 1 }}
                value={noteFor.text} onChange={(e) => { setNoteFor({ ...noteFor, text: e.target.value }) }} />
            </DialogContent>
            <DialogActions>
              <Button onClick={() => { setNoteFor(null) }}>{t('取消')}</Button>
              <Button variant="contained" disabled={patch.isPending}
                onClick={() => { patch.mutate({ id: noteFor.id, body: { note: noteFor.text } }) }}>{t('保存')}</Button>
            </DialogActions>
          </>
        )}
      </Dialog>
    </Box>
  )
}
