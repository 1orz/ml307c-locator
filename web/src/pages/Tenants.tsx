import DeleteIcon from '@mui/icons-material/Delete'
import EditIcon from '@mui/icons-material/Edit'
import {
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  IconButton,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  TextField,
  Typography,
} from '@mui/material'
import { DataGrid, type GridColDef } from '@mui/x-data-grid'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import dayjs from 'dayjs'
import { useState } from 'react'
import { api } from '../api/client'
import { useConfirm } from '../components/ConfirmProvider'
import type { Tenant } from '../api/types'
import { useT } from '../lib/i18n'

interface FormState {
  id: string | null
  name: string
  status: string
  plan: string
  maxDevices: string
  maxUsers: string
}

const EMPTY: FormState = { id: null, name: '', status: 'active', plan: 'standard', maxDevices: '0', maxUsers: '0' }

export default function Tenants() {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const t = useT()
  const tenants = useQuery({ queryKey: ['tenants'], queryFn: () => api.listTenants() })
  const [form, setForm] = useState<FormState | null>(null)

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['tenants'] })
  }
  const save = useMutation({
    mutationFn: (f: FormState) => {
      const body = {
        name: f.name,
        plan: f.plan,
        max_devices: Number(f.maxDevices) || 0,
        max_users: Number(f.maxUsers) || 0,
      }
      return f.id === null
        ? api.createTenant(body).then(() => undefined)
        : api.updateTenant(f.id, { ...body, status: f.status })
    },
    onSuccess: () => { setForm(null); invalidate() },
  })
  const del = useMutation({ mutationFn: (id: string) => api.deleteTenant(id), onSuccess: invalidate })

  // "used / limit" with ∞ for unlimited (0).
  const quota = (used?: number, max?: number): string =>
    `${String(used ?? 0)} / ${max !== undefined && max > 0 ? String(max) : '∞'}`

  const columns: GridColDef<Tenant>[] = [
    { field: 'name', headerName: t('名称'), flex: 1, minWidth: 120 },
    { field: 'plan', headerName: t('套餐'), width: 110, renderCell: (p) => p.row.plan ?? '—' },
    { field: 'devices', headerName: t('设备（已用/上限）'), width: 130, sortable: false, renderCell: (p) => quota(p.row.device_count, p.row.max_devices) },
    { field: 'users', headerName: t('用户（已用/上限）'), width: 130, sortable: false, renderCell: (p) => quota(p.row.user_count, p.row.max_users) },
    { field: 'status', headerName: t('状态'), width: 90, renderCell: (p) => <Chip size="small" label={p.row.status === 'active' ? t('正常') : t('停用')} color={p.row.status === 'active' ? 'success' : 'default'} /> },
    { field: 'created_at', headerName: t('创建时间'), width: 160, renderCell: (p) => dayjs(p.row.created_at).format('YYYY-MM-DD HH:mm') },
    {
      field: 'actions',
      headerName: t('操作'),
      width: 96,
      sortable: false,
      renderCell: (p) => (
        <Stack direction="row" spacing={0.5}>
          <IconButton size="small" onClick={() => {
            setForm({
              id: p.row.id, name: p.row.name, status: p.row.status, plan: p.row.plan ?? 'standard',
              maxDevices: String(p.row.max_devices ?? 0), maxUsers: String(p.row.max_users ?? 0),
            })
          }}>
            <EditIcon fontSize="small" />
          </IconButton>
          <IconButton size="small" color="error" onClick={() => {
            void confirm({
              title: t('删除租户'),
              message: `${t('确定删除租户')}「${p.row.name}」${t('吗？若该租户下仍有设备将无法删除。')}`,
              confirmText: t('删除'),
              danger: true,
            }).then((ok) => { if (ok) del.mutate(p.row.id) })
          }}>
            <DeleteIcon fontSize="small" />
          </IconButton>
        </Stack>
      ),
    },
  ]

  return (
    <Box sx={{ p: 2, height: '100%', display: 'flex', flexDirection: 'column' }}>
      <Stack direction="row" sx={{ mb: 2, alignItems: 'center' }}>
        <Typography variant="h6" sx={{ flexGrow: 1 }}>{t('租户管理')}</Typography>
        <Button variant="contained" onClick={() => { setForm({ ...EMPTY }) }}>{t('新增租户')}</Button>
      </Stack>
      <Box sx={{ flexGrow: 1 }}>
        <DataGrid rows={tenants.data ?? []} columns={columns} getRowId={(r) => r.id} loading={tenants.isLoading} disableRowSelectionOnClick />
      </Box>

      <Dialog open={form !== null} onClose={() => { setForm(null) }} fullWidth maxWidth="xs">
        {form !== null && (
          <>
            <DialogTitle>{form.id === null ? t('新增租户') : t('编辑租户')}</DialogTitle>
            <DialogContent>
              <Stack spacing={2} sx={{ mt: 1 }}>
                <TextField label={t('租户名称')} value={form.name} size="small" fullWidth
                  onChange={(e) => { setForm({ ...form, name: e.target.value }) }} />
                <TextField label={t('套餐')} value={form.plan} size="small" fullWidth
                  onChange={(e) => { setForm({ ...form, plan: e.target.value }) }} />
                <Stack direction="row" spacing={1}>
                  <TextField label={t('设备上限（0=不限）')} type="number" value={form.maxDevices} size="small" sx={{ flex: 1 }}
                    onChange={(e) => { setForm({ ...form, maxDevices: e.target.value }) }} />
                  <TextField label={t('用户上限（0=不限）')} type="number" value={form.maxUsers} size="small" sx={{ flex: 1 }}
                    onChange={(e) => { setForm({ ...form, maxUsers: e.target.value }) }} />
                </Stack>
                {form.id !== null && (
                  <FormControl size="small" fullWidth>
                    <InputLabel id="ts-label">{t('状态')}</InputLabel>
                    <Select labelId="ts-label" label={t('状态')} value={form.status}
                      onChange={(e) => { setForm({ ...form, status: e.target.value }) }}>
                      <MenuItem value="active">{t('正常')}</MenuItem>
                      <MenuItem value="disabled">{t('停用')}</MenuItem>
                    </Select>
                  </FormControl>
                )}
              </Stack>
            </DialogContent>
            <DialogActions>
              <Button onClick={() => { setForm(null) }}>{t('取消')}</Button>
              <Button variant="contained" disabled={form.name === '' || save.isPending} onClick={() => { save.mutate(form) }}>
                {form.id === null ? t('创建') : t('保存')}
              </Button>
            </DialogActions>
          </>
        )}
      </Dialog>
    </Box>
  )
}
