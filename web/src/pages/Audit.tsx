import { Box, Chip, Stack, Typography } from '@mui/material'
import { DataGrid, type GridColDef } from '@mui/x-data-grid'
import { useQuery } from '@tanstack/react-query'
import dayjs from 'dayjs'
import { api } from '../api/client'
import type { AuditLog } from '../api/types'
import { useT } from '../lib/i18n'

// actionLabel renders a method+path into a human-readable action.
function actionLabel(method: string, path: string): string {
  const has = (s: string) => path.includes(s)
  if (has('/arm')) return '布防'
  if (has('/disarm')) return '撤防'
  if (has('/ota') || has('/firmware/ota')) return '下发固件升级'
  if (has('/firmware/releases')) return method === 'DELETE' ? '删除固件版本' : '登记固件版本'
  if (has('/locate')) return '主动定位'
  if (has('/config')) return '修改设备配置'
  if (has('/commands')) return '下发命令'
  if (has('/track-mode')) return '临时高频追踪'
  if (has('/alerts/') && has('/ack')) return '处理告警'
  if (has('/notify/channels')) return method === 'DELETE' ? '删除通知渠道' : method === 'POST' ? '新增通知渠道' : '修改通知渠道'
  if (has('/geofences')) return method === 'DELETE' ? '删除围栏' : method === 'POST' ? '新增围栏' : '修改围栏'
  if (has('/groups')) return method === 'DELETE' ? '删除分组' : '新增分组'
  if (has('/devices')) return method === 'POST' ? '新增设备' : method === 'DELETE' ? '删除设备' : '编辑设备'
  if (has('/users')) return method === 'POST' ? '新增用户' : method === 'DELETE' ? '删除用户' : has('reset-password') ? '重置密码' : '编辑用户'
  if (has('/tenants')) return method === 'POST' ? '新增租户' : method === 'DELETE' ? '删除租户' : '编辑租户'
  if (has('/change-password')) return '修改密码'
  if (has('/auth/me')) return '修改个人资料'
  if (has('/discovered')) return '处理发现设备'
  return `${method} ${path}`
}

export default function Audit() {
  const t = useT()
  const logs = useQuery({ queryKey: ['audit'], queryFn: () => api.listAudit(300), refetchInterval: 20000 })

  const columns: GridColDef<AuditLog>[] = [
    { field: 'ts', headerName: t('时间'), width: 170, renderCell: (p) => dayjs(p.row.ts).format('YYYY-MM-DD HH:mm:ss') },
    { field: 'actor', headerName: t('操作者'), width: 180, renderCell: (p) => (p.row.actor !== '' ? p.row.actor : '—') },
    { field: 'action', headerName: t('操作'), flex: 1, minWidth: 160, sortable: false, renderCell: (p) => t(actionLabel(p.row.method, p.row.path)) },
    { field: 'path', headerName: t('接口'), flex: 1.4, minWidth: 200, renderCell: (p) => `${p.row.method} ${p.row.path}` },
    {
      field: 'status', headerName: t('结果'), width: 90,
      renderCell: (p) => <Chip size="small" color={p.row.status < 300 ? 'success' : 'warning'} label={String(p.row.status)} />,
    },
    { field: 'ip', headerName: 'IP', width: 130, renderCell: (p) => (p.row.ip !== undefined && p.row.ip !== '' ? p.row.ip : '—') },
  ]

  return (
    <Box sx={{ p: 2, height: '100%', display: 'flex', flexDirection: 'column' }}>
      <Stack direction="row" sx={{ mb: 2, alignItems: 'center' }}>
        <Typography variant="h6">{t('操作审计')}</Typography>
      </Stack>
      <Box sx={{ flexGrow: 1 }}>
        <DataGrid
          rows={logs.data ?? []}
          columns={columns}
          getRowId={(r) => r.id}
          loading={logs.isLoading}
          disableRowSelectionOnClick
          initialState={{ pagination: { paginationModel: { pageSize: 50, page: 0 } } }}
          pageSizeOptions={[50, 100, 200]}
        />
      </Box>
    </Box>
  )
}
