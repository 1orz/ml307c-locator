import DeleteIcon from '@mui/icons-material/Delete'
import DevicesIcon from '@mui/icons-material/DevicesOther'
import EditIcon from '@mui/icons-material/Edit'
import VpnKeyIcon from '@mui/icons-material/VpnKey'
import {
  Box,
  Button,
  Checkbox,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  IconButton,
  InputLabel,
  List,
  ListItemButton,
  ListItemText,
  MenuItem,
  Select,
  Stack,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material'
import { DataGrid, type GridColDef } from '@mui/x-data-grid'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../api/client'
import { useConfirm } from '../components/ConfirmProvider'
import type { Role, User } from '../api/types'
import { useT } from '../lib/i18n'
import { useAuth } from '../store/auth'

// Basic RFC-ish email format check used to gate create/edit/invite (the fields are
// type=email but not inside a validating <form>, so the browser never enforces it).
const isEmail = (s: string): boolean => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(s.trim())

export default function Users() {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const t = useT()
  const role = useAuth((s) => s.user?.role)
  const isSuper = role === 'superadmin'

  const users = useQuery({ queryKey: ['users'], queryFn: () => api.listUsers() })
  const tenants = useQuery({ queryKey: ['tenants'], queryFn: () => api.listTenants(), enabled: isSuper })

  const [open, setOpen] = useState(false)
  const [inviteOpen, setInviteOpen] = useState(false)
  const [editFor, setEditFor] = useState<User | null>(null)
  const [resetFor, setResetFor] = useState<User | null>(null)
  const [grantFor, setGrantFor] = useState<User | null>(null)
  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['users'] })
  }
  const del = useMutation({ mutationFn: (id: string) => api.deleteUser(id), onSuccess: invalidate })

  const columns: GridColDef<User>[] = [
    { field: 'email', headerName: t('邮箱'), flex: 1 },
    { field: 'name', headerName: t('姓名'), width: 160 },
    { field: 'role', headerName: t('角色'), width: 120 },
    { field: 'tenant_id', headerName: t('租户'), width: 160, renderCell: (p) => p.row.tenant_id ?? t('平台') },
    {
      field: 'actions',
      headerName: t('操作'),
      width: 180,
      sortable: false,
      renderCell: (p) => (
        <Stack direction="row">
          <Tooltip title={t('编辑')}>
            <IconButton size="small" onClick={() => { setEditFor(p.row) }}>
              <EditIcon fontSize="small" />
            </IconButton>
          </Tooltip>
          <Tooltip title={t('重置密码')}>
            <IconButton size="small" onClick={() => { setResetFor(p.row) }}>
              <VpnKeyIcon fontSize="small" />
            </IconButton>
          </Tooltip>
          {p.row.role !== 'superadmin' && (
            <Tooltip title={t('设备授权')}>
              <IconButton size="small" onClick={() => { setGrantFor(p.row) }}>
                <DevicesIcon fontSize="small" />
              </IconButton>
            </Tooltip>
          )}
          <Tooltip title={t('删除')}>
            <IconButton
              size="small"
              color="error"
              onClick={() => {
                void confirm({
                  title: t('删除用户'),
                  message: `${t('确定删除用户')}「${p.row.email}」${t('吗？')}`,
                  confirmText: t('删除'),
                  danger: true,
                }).then((ok) => {
                  if (ok) del.mutate(p.row.id)
                })
              }}
            >
              <DeleteIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        </Stack>
      ),
    },
  ]

  return (
    <Box sx={{ p: 2, height: '100%', display: 'flex', flexDirection: 'column' }}>
      <Stack direction="row" sx={{ mb: 2, alignItems: 'center' }}>
        <Typography variant="h6" sx={{ flexGrow: 1 }}>
          {t('用户管理')}
        </Typography>
        <Stack direction="row" spacing={1}>
          <Button variant="outlined" onClick={() => { setInviteOpen(true) }}>{t('邀请用户')}</Button>
          <Button variant="contained" onClick={() => { setOpen(true) }}>{t('新增用户')}</Button>
        </Stack>
      </Stack>
      <Box sx={{ flexGrow: 1 }}>
        <DataGrid
          rows={users.data ?? []}
          columns={columns}
          getRowId={(r) => r.id}
          loading={users.isLoading}
          disableRowSelectionOnClick
        />
      </Box>

      {open && (
        <CreateUserDialog
          isSuper={isSuper}
          tenants={(tenants.data ?? []).map((t) => ({ id: t.id, name: t.name }))}
          onClose={() => {
            setOpen(false)
          }}
          onCreated={() => {
            setOpen(false)
            invalidate()
          }}
        />
      )}
      {inviteOpen && (
        <InviteUserDialog
          isSuper={isSuper}
          tenants={(tenants.data ?? []).map((t) => ({ id: t.id, name: t.name }))}
          onClose={() => { setInviteOpen(false) }}
        />
      )}
      {editFor && (
        <EditUserDialog
          user={editFor}
          isSuper={isSuper}
          onClose={() => { setEditFor(null) }}
          onSaved={() => { setEditFor(null); invalidate() }}
        />
      )}
      {resetFor && (
        <ResetPwdDialog user={resetFor} onClose={() => { setResetFor(null) }} />
      )}
      {grantFor && (
        <GrantsDialog user={grantFor} onClose={() => { setGrantFor(null) }} />
      )}
    </Box>
  )
}

// GrantsDialog manages a user's per-device visibility. No devices selected = the
// user sees the whole tenant (unrestricted); any selection restricts them to it.
function GrantsDialog(props: { user: User; onClose: () => void }) {
  const t = useT()
  const qc = useQueryClient()
  const devices = useQuery({ queryKey: ['devices'], queryFn: () => api.listDevices() })
  const grants = useQuery({ queryKey: ['user-grants', props.user.id], queryFn: () => api.getUserDevices(props.user.id) })
  const [sel, setSel] = useState<Set<string> | null>(null)
  const current = sel ?? new Set(grants.data ?? [])
  const toggle = (id: string) => {
    const next = new Set(current)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    setSel(next)
  }
  const save = useMutation({
    mutationFn: () => api.setUserDevices(props.user.id, [...current]),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ['user-grants', props.user.id] })
      props.onClose()
    },
  })

  return (
    <Dialog open onClose={props.onClose} fullWidth maxWidth="sm">
      <DialogTitle>{t('设备授权')} · {props.user.email}</DialogTitle>
      <DialogContent>
        <Typography variant="body2" color="text.secondary" sx={{ mb: 1 }}>
          {t('勾选后该用户只能看到所选设备；')}<b>{t('不勾选任何设备＝可见本租户全部设备')}</b>。
        </Typography>
        <List dense sx={{ maxHeight: 340, overflow: 'auto', border: 1, borderColor: 'divider', borderRadius: 1 }}>
          {(devices.data ?? []).map((d) => (
            <ListItemButton key={d.id} onClick={() => { toggle(d.id) }} sx={{ py: 0.25 }}>
              <Checkbox size="small" edge="start" checked={current.has(d.id)} tabIndex={-1} disableRipple />
              <ListItemText primary={d.name || d.sn} secondary={d.sn}
                slotProps={{ primary: { variant: 'body2' }, secondary: { variant: 'caption' } }} />
            </ListItemButton>
          ))}
        </List>
        <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mt: 1 }}>
          {t('已选')} {current.size} {t('台')}{current.size === 0 ? t('（不受限）') : ''}
        </Typography>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('取消')}</Button>
        <Button variant="contained" disabled={save.isPending || grants.isLoading} onClick={() => { save.mutate() }}>{t('保存')}</Button>
      </DialogActions>
    </Dialog>
  )
}

function EditUserDialog(props: { user: User; isSuper: boolean; onClose: () => void; onSaved: () => void }) {
  const t = useT()
  const [name, setName] = useState(props.user.name)
  const [email, setEmail] = useState(props.user.email)
  const [role, setRole] = useState<Role>(props.user.role)
  const [status, setStatus] = useState(props.user.status ?? 'active')

  const roles: Role[] = props.isSuper
    ? ['superadmin', 'admin', 'operator', 'viewer']
    : ['admin', 'operator', 'viewer']

  const save = useMutation({
    mutationFn: () => api.updateUser(props.user.id, { name, email, role, status }),
    onSuccess: props.onSaved,
  })

  return (
    <Dialog open onClose={props.onClose} fullWidth>
      <DialogTitle>{t('编辑用户')}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          <TextField label={t('邮箱')} type="email" value={email} onChange={(e) => { setEmail(e.target.value) }} size="small" />
          <TextField label={t('姓名')} value={name} onChange={(e) => { setName(e.target.value) }} size="small" />
          <FormControl size="small" fullWidth>
            <InputLabel id="er-label">{t('角色')}</InputLabel>
            <Select labelId="er-label" label={t('角色')} value={role} onChange={(e) => { setRole(e.target.value) }}>
              {roles.map((r) => (
                <MenuItem key={r} value={r}>{r}</MenuItem>
              ))}
            </Select>
          </FormControl>
          <FormControl size="small" fullWidth>
            <InputLabel id="est-label">{t('状态')}</InputLabel>
            <Select labelId="est-label" label={t('状态')} value={status} onChange={(e) => { setStatus(e.target.value) }}>
              <MenuItem value="active">{t('启用')}</MenuItem>
              <MenuItem value="disabled">{t('停用')}</MenuItem>
            </Select>
          </FormControl>
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('取消')}</Button>
        <Button variant="contained" disabled={save.isPending || !isEmail(email)} onClick={() => { save.mutate() }}>
          {t('保存')}
        </Button>
      </DialogActions>
    </Dialog>
  )
}

function ResetPwdDialog(props: { user: User; onClose: () => void }) {
  const t = useT()
  const [pw, setPw] = useState('')
  const reset = useMutation({
    mutationFn: () => api.resetUserPassword(props.user.id, pw),
    onSuccess: props.onClose,
  })
  return (
    <Dialog open onClose={props.onClose} fullWidth maxWidth="xs">
      <DialogTitle>{t('重置密码')} · {props.user.email}</DialogTitle>
      <DialogContent>
        <TextField
          label={t('新密码（至少 6 位）')}
          type="password"
          value={pw}
          onChange={(e) => { setPw(e.target.value) }}
          size="small"
          fullWidth
          sx={{ mt: 1 }}
        />
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('取消')}</Button>
        <Button variant="contained" disabled={pw.length < 6 || reset.isPending} onClick={() => { reset.mutate() }}>
          {t('重置')}
        </Button>
      </DialogActions>
    </Dialog>
  )
}

function CreateUserDialog(props: {
  isSuper: boolean
  tenants: { id: string; name: string }[]
  onClose: () => void
  onCreated: () => void
}) {
  const t = useT()
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [name, setName] = useState('')
  const [role, setRole] = useState<Role>('viewer')
  const [tenantId, setTenantId] = useState('')

  const roles: Role[] = props.isSuper
    ? ['superadmin', 'admin', 'operator', 'viewer']
    : ['admin', 'operator', 'viewer']

  const needsTenant = props.isSuper && role !== 'superadmin'

  const create = useMutation({
    mutationFn: () =>
      api.createUser({
        email,
        password,
        name,
        role,
        ...(needsTenant ? { tenant_id: tenantId } : {}),
      }),
    onSuccess: props.onCreated,
  })

  const valid = isEmail(email) && password !== '' && (!needsTenant || tenantId !== '')

  return (
    <Dialog open onClose={props.onClose} fullWidth>
      <DialogTitle>{t('新增用户')}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          <TextField
            label={t('邮箱')}
            value={email}
            onChange={(e) => {
              setEmail(e.target.value)
            }}
            size="small"
            type="email"
          />
          <TextField
            label={t('初始密码')}
            value={password}
            onChange={(e) => {
              setPassword(e.target.value)
            }}
            size="small"
            type="password"
          />
          <TextField
            label={t('姓名')}
            value={name}
            onChange={(e) => {
              setName(e.target.value)
            }}
            size="small"
          />
          <FormControl size="small" fullWidth>
            <InputLabel id="r-label">{t('角色')}</InputLabel>
            <Select
              labelId="r-label"
              label="角色"
              value={role}
              onChange={(e) => {
                setRole(e.target.value)
              }}
            >
              {roles.map((r) => (
                <MenuItem key={r} value={r}>
                  {r}
                </MenuItem>
              ))}
            </Select>
          </FormControl>
          {needsTenant && (
            <FormControl size="small" fullWidth>
              <InputLabel id="ut-label">{t('租户')}</InputLabel>
              <Select
                labelId="ut-label"
                label={t('租户')}
                value={tenantId}
                onChange={(e) => {
                  setTenantId(e.target.value)
                }}
              >
                {props.tenants.map((t) => (
                  <MenuItem key={t.id} value={t.id}>
                    {t.name}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
          )}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('取消')}</Button>
        <Button
          variant="contained"
          disabled={!valid || create.isPending}
          onClick={() => {
            create.mutate()
          }}
        >
          {t('创建')}
        </Button>
      </DialogActions>
    </Dialog>
  )
}

// InviteUserDialog issues an invitation link (emailed if SMTP is configured, and
// always shown so an admin can copy it manually).
function InviteUserDialog(props: { isSuper: boolean; tenants: { id: string; name: string }[]; onClose: () => void }) {
  const t = useT()
  const [email, setEmail] = useState('')
  const [name, setName] = useState('')
  const [role, setRole] = useState<Role>('viewer')
  const [tenantId, setTenantId] = useState('')
  const [link, setLink] = useState<string | null>(null)
  const [copied, setCopied] = useState(false)
  const roles: Role[] = ['admin', 'operator', 'viewer']
  const needsTenant = props.isSuper

  const invite = useMutation({
    mutationFn: () => api.inviteUser({ email, name, role, ...(needsTenant ? { tenant_id: tenantId } : {}) }),
    onSuccess: (r) => { setLink(r.link) },
  })
  const err = invite.error instanceof Error ? invite.error.message : null
  const valid = isEmail(email) && (!needsTenant || tenantId !== '')

  return (
    <Dialog open onClose={props.onClose} fullWidth>
      <DialogTitle>{t('邀请用户')}</DialogTitle>
      <DialogContent>
        {link !== null ? (
          <Stack spacing={2} sx={{ mt: 1 }}>
            <Typography variant="body2" color="text.secondary">
              {t('邀请已创建。若已配置邮件将自动发送；也可复制以下链接发给对方：')}
            </Typography>
            <TextField size="small" fullWidth value={link} slotProps={{ input: { readOnly: true } }} />
            <Button onClick={() => { void navigator.clipboard.writeText(link).then(() => { setCopied(true) }).catch(() => undefined) }}>
              {copied ? t('已复制') : t('复制链接')}
            </Button>
          </Stack>
        ) : (
          <Stack spacing={2} sx={{ mt: 1 }}>
            {err !== null && <Typography variant="body2" color="error">{err}</Typography>}
            <TextField label={t('邮箱')} type="email" size="small" value={email} onChange={(e) => { setEmail(e.target.value) }} />
            <TextField label={t('姓名')} size="small" value={name} onChange={(e) => { setName(e.target.value) }} />
            <FormControl size="small" fullWidth>
              <InputLabel id="ir-label">{t('角色')}</InputLabel>
              <Select labelId="ir-label" label={t('角色')} value={role} onChange={(e) => { setRole(e.target.value) }}>
                {roles.map((r) => (<MenuItem key={r} value={r}>{r}</MenuItem>))}
              </Select>
            </FormControl>
            {needsTenant && (
              <FormControl size="small" fullWidth>
                <InputLabel id="it-label">{t('租户')}</InputLabel>
                <Select labelId="it-label" label={t('租户')} value={tenantId} onChange={(e) => { setTenantId(e.target.value) }}>
                  {props.tenants.map((tn) => (<MenuItem key={tn.id} value={tn.id}>{tn.name}</MenuItem>))}
                </Select>
              </FormControl>
            )}
          </Stack>
        )}
      </DialogContent>
      <DialogActions>
        <Button onClick={props.onClose}>{t('关闭')}</Button>
        {link === null && (
          <Button variant="contained" disabled={!valid || invite.isPending} onClick={() => { invite.mutate() }}>
            {t('发送邀请')}
          </Button>
        )}
      </DialogActions>
    </Dialog>
  )
}
