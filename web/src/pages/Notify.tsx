import AddIcon from '@mui/icons-material/Add'
import DeleteIcon from '@mui/icons-material/Delete'
import EditIcon from '@mui/icons-material/Edit'
import SendIcon from '@mui/icons-material/Send'
import {
  Alert as MuiAlert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormControlLabel,
  IconButton,
  InputLabel,
  MenuItem,
  OutlinedInput,
  Select,
  type SelectChangeEvent,
  Snackbar,
  Stack,
  Switch,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material'
import { DataGrid, type GridColDef } from '@mui/x-data-grid'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api } from '../api/client'
import type { NotifyChannel, NotifyChannelInput } from '../api/types'
import ErrorAlert from '../components/ErrorAlert'
import { useConfirm } from '../components/ConfirmProvider'
import { useT } from '../lib/i18n'
import { useAuth } from '../store/auth'

const TYPE_LABEL: Record<string, string> = {
  feishu: '飞书',
  webhook: '通用 Webhook',
  sms: '短信',
  email: '邮件',
  webpush: '浏览器推送',
}
const SEV_LABEL: Record<string, string> = { info: '普通', warning: '警告', critical: '严重' }
const EVENT_LABEL: Record<string, string> = {
  geofence_enter: '进入围栏',
  geofence_exit: '离开围栏',
  movement: '移动报警',
  low_battery: '低电量',
  offline: '设备离线',
}
const EVENT_OPTIONS: [string, string][] = Object.entries(EVENT_LABEL)

type ChannelType = 'feishu' | 'webhook' | 'sms' | 'email' | 'webpush'

// channelUsesURL reports whether the type carries its target in the url field.
function channelUsesURL(t: ChannelType): boolean {
  return t === 'feishu' || t === 'webhook'
}

interface FormState {
  id: string | null
  name: string
  type: ChannelType
  url: string
  secret: string
  min_severity: 'info' | 'warning' | 'critical'
  event_types: string[]
  enabled: boolean
  tenant_id: string
  // sms (Aliyun) config
  smsAkId: string
  smsAkSecret: string
  smsSign: string
  smsTpl: string
  smsPhones: string // comma/space separated
  // email config
  emailRecipients: string // comma/space separated
  // quiet hours (DND)
  quietStart: string
  quietEnd: string
  quietTz: string
}

const EMPTY_FORM: FormState = {
  id: null,
  name: '',
  type: 'feishu',
  url: '',
  secret: '',
  min_severity: 'warning',
  event_types: [],
  enabled: true,
  tenant_id: '',
  smsAkId: '',
  smsAkSecret: '',
  smsSign: '',
  smsTpl: '',
  smsPhones: '',
  emailRecipients: '',
  quietStart: '',
  quietEnd: '',
  quietTz: 'Asia/Shanghai',
}

// splitList turns a comma/space/newline separated string into a trimmed list.
function splitList(s: string): string[] {
  return s
    .split(/[\s,]+/)
    .map((x) => x.trim())
    .filter((x) => x !== '')
}

// buildConfig assembles the type-specific config object sent to the server.
function buildConfig(f: FormState): Record<string, unknown> | null {
  if (f.type === 'sms') {
    const cfg: Record<string, unknown> = {
      access_key_id: f.smsAkId,
      sign_name: f.smsSign,
      template_code: f.smsTpl,
      phones: splitList(f.smsPhones),
    }
    // Omit the secret when blank so an edit that leaves it empty (= keep existing)
    // never overwrites the stored key; the server preserves it on its side too.
    if (f.smsAkSecret !== '') cfg.access_key_secret = f.smsAkSecret
    return cfg
  }
  if (f.type === 'email') {
    return { recipients: splitList(f.emailRecipients) }
  }
  return null
}

export default function Notify() {
  const qc = useQueryClient()
  const confirm = useConfirm()
  const t = useT()
  const isSuper = useAuth((s) => s.user?.role === 'superadmin')

  const channels = useQuery({ queryKey: ['notify-channels'], queryFn: () => api.listNotifyChannels() })
  const tenants = useQuery({ queryKey: ['tenants'], queryFn: () => api.listTenants(), enabled: isSuper })

  const [form, setForm] = useState<FormState | null>(null)
  const [toast, setToast] = useState<{ msg: string; ok: boolean } | null>(null)

  const invalidate = () => {
    void qc.invalidateQueries({ queryKey: ['notify-channels'] })
  }

  const save = useMutation({
    mutationFn: async (f: FormState) => {
      const base = {
        name: f.name,
        url: f.url,
        min_severity: f.min_severity,
        event_types: f.event_types,
        enabled: f.enabled,
        quiet_start: f.quietStart,
        quiet_end: f.quietEnd,
        quiet_tz: f.quietTz,
      }
      if (f.id === null) {
        await api.createNotifyChannel({
          ...base,
          type: f.type,
          secret: f.secret,
          config: buildConfig(f),
          tenant_id: isSuper ? f.tenant_id : undefined,
        })
        return
      }
      // update: send secret only when re-typed; send config for BOTH email and sms so
      // edits to phones/sign/template (or recipients) always persist. buildConfig omits a
      // blank access_key_secret and the server keeps the stored one, so the key survives
      // an edit that leaves it blank.
      const body: NotifyChannelInput = { ...base }
      if (f.secret !== '') body.secret = f.secret
      if (f.type === 'email' || f.type === 'sms') {
        body.config = buildConfig(f)
      }
      await api.updateNotifyChannel(f.id, body)
    },
    onSuccess: () => {
      setForm(null)
      invalidate()
    },
  })

  const del = useMutation({
    mutationFn: (id: string) => api.deleteNotifyChannel(id),
    onSuccess: invalidate,
  })

  const test = useMutation({
    mutationFn: (id: string) => api.testNotifyChannel(id),
    onSuccess: () => {
      setToast({ msg: t('测试通知已发送，请检查目标群/端点'), ok: true })
    },
    onError: (e: Error) => {
      setToast({ msg: e.message, ok: false })
    },
  })

  const openEdit = (c: NotifyChannel) => {
    const cfg = c.config ?? {}
    const str = (k: string): string => (typeof cfg[k] === 'string' ? cfg[k] : '')
    const list = (k: string): string => (Array.isArray(cfg[k]) ? (cfg[k] as unknown[]).join(', ') : '')
    setForm({
      ...EMPTY_FORM,
      id: c.id,
      name: c.name,
      type: c.type,
      url: c.url,
      secret: '',
      min_severity: c.min_severity,
      event_types: c.event_types ?? [],
      enabled: c.enabled,
      tenant_id: '',
      smsAkId: str('access_key_id'),
      smsAkSecret: '', // server withholds it; blank = keep on save
      smsSign: str('sign_name'),
      smsTpl: str('template_code'),
      smsPhones: list('phones'),
      emailRecipients: list('recipients'),
      quietStart: c.quiet_start ?? '',
      quietEnd: c.quiet_end ?? '',
      quietTz: c.quiet_tz ?? 'Asia/Shanghai',
    })
  }

  const askDelete = (c: NotifyChannel) => {
    void confirm({ title: t('删除通知渠道'), message: `${t('确定删除')}「${c.name}」？`, danger: true, confirmText: t('删除') }).then((ok) => {
      if (ok) del.mutate(c.id)
    })
  }

  const columns: GridColDef<NotifyChannel>[] = [
    { field: 'name', headerName: t('名称'), flex: 1, minWidth: 120 },
    { field: 'type', headerName: t('类型'), width: 120, renderCell: (p) => t(TYPE_LABEL[p.row.type] ?? p.row.type) },
    { field: 'url', headerName: t('地址'), flex: 1.5, minWidth: 180 },
    {
      field: 'min_severity',
      headerName: t('最低级别'),
      width: 100,
      renderCell: (p) => t(SEV_LABEL[p.row.min_severity] ?? p.row.min_severity),
    },
    {
      field: 'event_types',
      headerName: t('事件'),
      flex: 1,
      minWidth: 140,
      renderCell: (p) => {
        const ev = p.row.event_types ?? []
        return ev.length > 0 ? ev.map((ek) => t(EVENT_LABEL[ek] ?? ek)).join('、') : t('全部')
      },
    },
    {
      field: 'enabled',
      headerName: t('状态'),
      width: 90,
      renderCell: (p) => (
        <Chip size="small" color={p.row.enabled ? 'success' : 'default'} label={p.row.enabled ? t('启用') : t('停用')} />
      ),
    },
    {
      field: 'actions',
      headerName: t('操作'),
      width: 130,
      sortable: false,
      renderCell: (p) => (
        <Stack direction="row" spacing={0.5}>
          <Tooltip title={t('发送测试')}>
            <IconButton size="small" onClick={() => { test.mutate(p.row.id) }}>
              <SendIcon fontSize="small" />
            </IconButton>
          </Tooltip>
          <Tooltip title={t('编辑')}>
            <IconButton size="small" onClick={() => { openEdit(p.row) }}>
              <EditIcon fontSize="small" />
            </IconButton>
          </Tooltip>
          <Tooltip title={t('删除')}>
            <IconButton size="small" color="error" onClick={() => { askDelete(p.row) }}>
              <DeleteIcon fontSize="small" />
            </IconButton>
          </Tooltip>
        </Stack>
      ),
    },
  ]

  // Required-field validation per channel type: an SMS channel needs its Aliyun params
  // and at least one recipient (and a secret on create); an email channel needs at least
  // one recipient. Prevents saving a channel that can never deliver.
  const configIncomplete = (f: FormState): boolean => {
    if (f.type === 'sms') {
      return (
        f.smsAkId === '' || f.smsSign === '' || f.smsTpl === '' ||
        splitList(f.smsPhones).length === 0 ||
        (f.id === null && f.smsAkSecret === '')
      )
    }
    if (f.type === 'email') return splitList(f.emailRecipients).length === 0
    return false
  }
  const saveDisabled =
    form === null ||
    form.name === '' ||
    (channelUsesURL(form.type) && form.url === '') ||
    configIncomplete(form) ||
    (isSuper && form.id === null && form.tenant_id === '') ||
    save.isPending

  return (
    <Box sx={{ p: 2, height: '100%', display: 'flex', flexDirection: 'column' }}>
      <Stack direction="row" spacing={2} sx={{ mb: 1, alignItems: 'center' }}>
        <Typography variant="h6" sx={{ flexGrow: 1 }}>{t('通知推送')}</Typography>
        <Button variant="contained" startIcon={<AddIcon />} onClick={() => { setForm({ ...EMPTY_FORM }) }}>
          {t('新增渠道')}
        </Button>
      </Stack>
      <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
        {t('告警（围栏 / 移动 / 低电 / 离线）按渠道的最低级别与事件过滤后，主动推送到飞书机器人或自定义 Webhook，让你在不打开网页时也能被叫醒。')}
      </Typography>

      <Box sx={{ flexGrow: 1 }}>
        <DataGrid
          rows={channels.data ?? []}
          columns={columns}
          getRowId={(r) => r.id}
          loading={channels.isLoading}
          disableRowSelectionOnClick
          initialState={{ pagination: { paginationModel: { pageSize: 25, page: 0 } } }}
          pageSizeOptions={[25, 50, 100]}
        />
      </Box>

      <Dialog open={form !== null} onClose={() => { setForm(null) }} fullWidth maxWidth="sm">
        {form !== null && (
          <>
            <DialogTitle>{form.id === null ? t('新增通知渠道') : t('编辑通知渠道')}</DialogTitle>
            <DialogContent>
              <Stack spacing={2} sx={{ mt: 1 }}>
                <TextField label={t('名称')} value={form.name} size="small" fullWidth
                  onChange={(e) => { setForm({ ...form, name: e.target.value }) }} />
                <FormControl size="small" fullWidth disabled={form.id !== null}>
                  <InputLabel id="ty-label">{t('渠道类型')}</InputLabel>
                  <Select<ChannelType> labelId="ty-label" label={t('渠道类型')} value={form.type}
                    onChange={(e) => { setForm({ ...form, type: e.target.value }) }}>
                    <MenuItem value="feishu">{t('飞书机器人')}</MenuItem>
                    <MenuItem value="webhook">{t('通用 Webhook')}</MenuItem>
                    <MenuItem value="sms">{t('短信')}</MenuItem>
                    <MenuItem value="email">{t('邮件')}</MenuItem>
                    <MenuItem value="webpush">{t('浏览器推送')}</MenuItem>
                  </Select>
                </FormControl>

                {channelUsesURL(form.type) && (
                  <>
                    <TextField
                      label={form.type === 'feishu' ? t('飞书机器人 Webhook 地址') : t('Webhook 地址')}
                      value={form.url} size="small" fullWidth
                      onChange={(e) => { setForm({ ...form, url: e.target.value }) }}
                      placeholder={form.type === 'feishu' ? 'https://open.feishu.cn/open-apis/bot/v2/hook/xxxx' : 'https://...'}
                    />
                    <TextField
                      label={t('签名密钥（可选）')} value={form.secret} size="small" fullWidth
                      onChange={(e) => { setForm({ ...form, secret: e.target.value }) }}
                      helperText={form.id !== null ? t('留空＝保持不变；飞书开启"签名校验"时填写') : t('飞书开启"签名校验"时填写')}
                    />
                  </>
                )}

                {form.type === 'sms' && (
                  <>
                    <TextField label={t('阿里云 AccessKey ID')} value={form.smsAkId} size="small" fullWidth
                      onChange={(e) => { setForm({ ...form, smsAkId: e.target.value }) }} />
                    <TextField label={t('阿里云 AccessKey Secret')} value={form.smsAkSecret} size="small" fullWidth type="password"
                      onChange={(e) => { setForm({ ...form, smsAkSecret: e.target.value }) }}
                      helperText={form.id !== null ? t('留空＝保持不变') : ' '} />
                    <TextField label={t('短信签名（SignName）')} value={form.smsSign} size="small" fullWidth
                      onChange={(e) => { setForm({ ...form, smsSign: e.target.value }) }} />
                    <TextField label={t('短信模板 Code')} value={form.smsTpl} size="small" fullWidth
                      onChange={(e) => { setForm({ ...form, smsTpl: e.target.value }) }}
                      helperText={t('模板需含变量 ${device} 与 ${type}')} />
                    <TextField label={t('接收手机号（逗号分隔）')} value={form.smsPhones} size="small" fullWidth
                      onChange={(e) => { setForm({ ...form, smsPhones: e.target.value }) }} />
                  </>
                )}

                {form.type === 'email' && (
                  <TextField label={t('收件人邮箱（逗号分隔）')} value={form.emailRecipients} size="small" fullWidth multiline minRows={2}
                    onChange={(e) => { setForm({ ...form, emailRecipients: e.target.value }) }}
                    helperText={t('需在服务器配置 SMTP（SMTP_HOST 等）后方可发送')} />
                )}

                {form.type === 'webpush' && (
                  <MuiAlert severity="info">{t('浏览器推送会发送给本租户所有已在“系统设置”中开启推送的用户，无需填写地址。')}</MuiAlert>
                )}
                <FormControl size="small" fullWidth>
                  <InputLabel id="sev-label">{t('最低触发级别')}</InputLabel>
                  <Select labelId="sev-label" label={t('最低触发级别')} value={form.min_severity}
                    onChange={(e) => {
                      const v = e.target.value
                      setForm({ ...form, min_severity: v === 'info' ? 'info' : v === 'critical' ? 'critical' : 'warning' })
                    }}>
                    <MenuItem value="info">{t('普通及以上')}</MenuItem>
                    <MenuItem value="warning">{t('警告及以上')}</MenuItem>
                    <MenuItem value="critical">{t('仅严重')}</MenuItem>
                  </Select>
                </FormControl>
                <FormControl size="small" fullWidth>
                  <InputLabel id="ev-label">{t('触发事件（留空＝全部）')}</InputLabel>
                  <Select<string[]>
                    labelId="ev-label" multiple value={form.event_types}
                    input={<OutlinedInput label={t('触发事件（留空＝全部）')} />}
                    onChange={(e: SelectChangeEvent<string[]>) => {
                      const v = e.target.value
                      setForm({ ...form, event_types: typeof v === 'string' ? v.split(',') : v })
                    }}
                    renderValue={(sel) => sel.map((ek) => t(EVENT_LABEL[ek] ?? ek)).join('、')}
                  >
                    {EVENT_OPTIONS.map(([value, label]) => (
                      <MenuItem key={value} value={value}>{t(label)}</MenuItem>
                    ))}
                  </Select>
                </FormControl>
                {isSuper && form.id === null && (
                  <FormControl size="small" fullWidth>
                    <InputLabel id="tn-label">{t('租户')}</InputLabel>
                    <Select labelId="tn-label" label={t('租户')} value={form.tenant_id}
                      onChange={(e) => { setForm({ ...form, tenant_id: e.target.value }) }}>
                      {(tenants.data ?? []).map((tn) => (
                        <MenuItem key={tn.id} value={tn.id}>{tn.name}</MenuItem>
                      ))}
                    </Select>
                  </FormControl>
                )}
                <Typography variant="caption" color="text.secondary">
                  {t('免打扰时段（此时段内产生的告警不推送；跨零点可用，如 22:00–07:00）')}
                </Typography>
                <Stack direction="row" spacing={1}>
                  <TextField label={t('开始')} type="time" value={form.quietStart} size="small" sx={{ flex: 1 }}
                    slotProps={{ inputLabel: { shrink: true } }}
                    onChange={(e) => { setForm({ ...form, quietStart: e.target.value }) }} />
                  <TextField label={t('结束')} type="time" value={form.quietEnd} size="small" sx={{ flex: 1 }}
                    slotProps={{ inputLabel: { shrink: true } }}
                    onChange={(e) => { setForm({ ...form, quietEnd: e.target.value }) }} />
                  <TextField label={t('时区')} value={form.quietTz} size="small" sx={{ flex: 1.4 }}
                    onChange={(e) => { setForm({ ...form, quietTz: e.target.value }) }} />
                </Stack>
                <FormControlLabel
                  control={<Switch checked={form.enabled} onChange={(e) => { setForm({ ...form, enabled: e.target.checked }) }} />}
                  label={t('启用')}
                />
                {save.error ? <ErrorAlert error={save.error} /> : null}
              </Stack>
            </DialogContent>
            <DialogActions>
              <Button onClick={() => { setForm(null) }}>{t('取消')}</Button>
              <Button variant="contained" disabled={saveDisabled} onClick={() => { save.mutate(form) }}>{t('保存')}</Button>
            </DialogActions>
          </>
        )}
      </Dialog>

      <Snackbar
        open={toast !== null}
        autoHideDuration={5000}
        onClose={() => { setToast(null) }}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}
      >
        <MuiAlert severity={toast?.ok ? 'success' : 'error'} variant="filled" onClose={() => { setToast(null) }}>
          {toast?.msg ?? ''}
        </MuiAlert>
      </Snackbar>
    </Box>
  )
}
