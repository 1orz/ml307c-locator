import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  FormControl,
  FormControlLabel,
  Radio,
  RadioGroup,
  Stack,
  Switch,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
} from '@mui/material'
import { useMutation } from '@tanstack/react-query'
import { useEffect, useState } from 'react'
import { ApiError, api } from '../api/client'
import { BASEMAPS, getBasemap } from '../lib/basemaps'
import { useT } from '../lib/i18n'
import { FRONTEND_VERSION } from '../lib/version'
import { disablePush, enablePush, isPushSubscribed, pushSupported } from '../lib/push'
import { useAuth } from '../store/auth'
import { useSettings, type ThemeMode } from '../store/settings'

// PushCard lets each user turn on browser (Web Push) notifications so alerts
// arrive even when the web app is closed.
function PushCard() {
  const t = useT()
  const [supported] = useState(pushSupported())
  const [subscribed, setSubscribed] = useState(false)
  const [busy, setBusy] = useState(false)
  const [err, setErr] = useState<string | null>(null)

  useEffect(() => {
    void isPushSubscribed().then(setSubscribed)
  }, [])

  const toggle = (on: boolean) => {
    setBusy(true)
    setErr(null)
    ;(on ? enablePush() : disablePush())
      .then(() => { setSubscribed(on) })
      .catch((e: unknown) => { setErr(e instanceof Error ? e.message : String(e)) })
      .finally(() => { setBusy(false) })
  }

  return (
    <Card>
      <CardContent>
        <Typography variant="subtitle1" sx={{ mb: 1 }}>
          {t('浏览器通知')}
        </Typography>
        <FormControlLabel
          control={
            <Switch
              checked={subscribed}
              disabled={!supported || busy}
              onChange={(e) => { toggle(e.target.checked) }}
            />
          }
          label={t('开启浏览器推送（关闭网页也能收到告警）')}
        />
        {!supported && <Alert severity="info" sx={{ mt: 1 }}>{t('此浏览器不支持推送通知。')}</Alert>}
        {err !== null && <Alert severity="error" sx={{ mt: 1 }}>{err}</Alert>}
        <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mt: 1 }}>
          {t('需管理员在“通知推送”中启用一个 Web Push 渠道，推送才会下发。')}
        </Typography>
      </CardContent>
    </Card>
  )
}

// 密码强度规则：8–32 位，必须同时包含大写、小写、数字、符号。
// 返回第一条未满足的提示；全部满足返回 null。
function passwordPolicyError(pw: string): string | null {
  if (pw.length < 8 || pw.length > 32) return '密码长度需为 8–32 位'
  if (!/[a-z]/.test(pw)) return '需包含小写字母'
  if (!/[A-Z]/.test(pw)) return '需包含大写字母'
  if (!/[0-9]/.test(pw)) return '需包含数字'
  if (!/[^A-Za-z0-9]/.test(pw)) return '需包含符号（如 !@#$ 等）'
  return null
}

function AccountCard() {
  const t = useT()
  const user = useAuth((s) => s.user)
  const setUser = useAuth((s) => s.setUser)
  const [name, setName] = useState(user?.name ?? '')
  const [oldPw, setOldPw] = useState('')
  const [newPw, setNewPw] = useState('')
  const [newPw2, setNewPw2] = useState('')

  const saveName = useMutation({
    mutationFn: () => api.updateMe({ name }),
    onSuccess: (u) => {
      setUser(u)
    },
  })
  const changePw = useMutation({
    mutationFn: () => api.changePassword(oldPw, newPw),
    onSuccess: () => {
      setOldPw('')
      setNewPw('')
      setNewPw2('')
    },
  })
  const pwErr = changePw.error instanceof ApiError ? changePw.error.message : null

  // 仅在用户开始输入后才提示，避免空表单一上来就报红。
  const policyErr = newPw === '' ? null : passwordPolicyError(newPw)
  const mismatch = newPw2 !== '' && newPw !== newPw2
  const canSubmit =
    oldPw !== '' && policyErr === null && newPw !== '' && newPw === newPw2 && !changePw.isPending

  return (
    <Card>
      <CardContent>
        <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
          {t('账号')} · {user?.email}
        </Typography>
        <Stack spacing={2}>
          <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
            <TextField
              label={t('显示名称')}
              size="small"
              value={name}
              onChange={(e) => { setName(e.target.value) }}
              sx={{ flex: 1 }}
            />
            <Button variant="outlined" disabled={saveName.isPending} onClick={() => { saveName.mutate() }}>
              {t('保存')}
            </Button>
          </Stack>
          {saveName.isSuccess && <Alert severity="success">{t('名称已更新。')}</Alert>}

          <Typography variant="body2" color="text.secondary">
            {t('修改密码')}
          </Typography>
          {pwErr && <Alert severity="error">{pwErr}</Alert>}
          {changePw.isSuccess && <Alert severity="success">{t('密码已修改。')}</Alert>}
          <TextField
            label={t('当前密码')}
            type="password"
            size="small"
            value={oldPw}
            autoComplete="current-password"
            onChange={(e) => { setOldPw(e.target.value) }}
          />
          <TextField
            label={t('新密码')}
            type="password"
            size="small"
            value={newPw}
            autoComplete="new-password"
            onChange={(e) => { setNewPw(e.target.value) }}
            error={policyErr !== null}
            helperText={policyErr !== null ? t(policyErr) : t('8–32 位，需含大写、小写、数字和符号')}
          />
          <TextField
            label={t('确认新密码')}
            type="password"
            size="small"
            value={newPw2}
            autoComplete="new-password"
            onChange={(e) => { setNewPw2(e.target.value) }}
            error={mismatch}
            helperText={mismatch ? t('两次输入的密码不一致') : ' '}
          />
          <Box>
            <Button
              variant="contained"
              disabled={!canSubmit}
              onClick={() => { changePw.mutate() }}
            >
              {t('修改密码')}
            </Button>
          </Box>
        </Stack>
      </CardContent>
    </Card>
  )
}

// PlatformCard lets any user rename the platform (shown in the top bar, browser tab
// title and login page). Empty = the built-in bilingual default. Stored per-browser.
function PlatformCard() {
  const t = useT()
  const platformName = useSettings((s) => s.platformName)
  const setPlatformName = useSettings((s) => s.setPlatformName)
  const [name, setName] = useState(platformName)
  const dirty = name !== platformName

  return (
    <Card>
      <CardContent>
        <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
          {t('平台名称')}
        </Typography>
        <Stack direction="row" spacing={1} sx={{ alignItems: 'flex-start' }}>
          <TextField
            size="small"
            fullWidth
            value={name}
            placeholder={t('app.title')}
            onChange={(e) => { setName(e.target.value) }}
            helperText={`${t('显示在顶栏、浏览器标签与登录页；留空＝使用默认名称。')} · 前端 v${FRONTEND_VERSION}`}
          />
          <Button
            variant="contained"
            disabled={!dirty}
            onClick={() => { setPlatformName(name.trim()) }}
            sx={{ mt: 0.25 }}
          >
            {t('保存')}
          </Button>
        </Stack>
        {platformName !== '' && (
          <Button size="small" sx={{ mt: 1 }} onClick={() => { setName(''); setPlatformName('') }}>
            {t('恢复默认名称')}
          </Button>
        )}
      </CardContent>
    </Card>
  )
}

export default function Settings() {
  const basemapId = useSettings((s) => s.basemapId)
  const tiandituKey = useSettings((s) => s.tiandituKey)
  const themeMode = useSettings((s) => s.themeMode)
  const setBasemap = useSettings((s) => s.setBasemap)
  const setTiandituKey = useSettings((s) => s.setTiandituKey)
  const setThemeMode = useSettings((s) => s.setThemeMode)
  const lang = useSettings((s) => s.lang)
  const setLang = useSettings((s) => s.setLang)
  const t = useT()

  const current = getBasemap(basemapId)

  return (
    <Box sx={{ p: { xs: 2, md: 3 }, height: '100%', overflow: 'auto' }}>
      <Typography variant="h6" sx={{ mb: 2 }}>
        {t('系统设置')}
      </Typography>

      <Stack spacing={3} sx={{ maxWidth: 680 }}>
        <PlatformCard />
        <AccountCard />
        <PushCard />

        <Card>
          <CardContent>
            <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
              {t('主题')}
            </Typography>
            <ToggleButtonGroup
              exclusive
              size="small"
              value={themeMode}
              onChange={(_, v: string | null) => {
                if (v) setThemeMode(v as ThemeMode)
              }}
            >
              <ToggleButton value="light">{t('日间')}</ToggleButton>
              <ToggleButton value="dark">{t('夜间')}</ToggleButton>
              <ToggleButton value="system">{t('跟随系统')}</ToggleButton>
            </ToggleButtonGroup>
          </CardContent>
        </Card>

        <Card>
          <CardContent>
            <Typography variant="subtitle1" sx={{ mb: 1.5 }}>
              {t('settings.language')}
            </Typography>
            <ToggleButtonGroup
              exclusive
              size="small"
              value={lang}
              onChange={(_, v: string | null) => {
                if (v === 'zh' || v === 'en') setLang(v)
              }}
            >
              <ToggleButton value="zh">中文</ToggleButton>
              <ToggleButton value="en">English</ToggleButton>
            </ToggleButtonGroup>
          </CardContent>
        </Card>

        <Card>
          <CardContent>
            <Typography variant="subtitle1" sx={{ mb: 1 }}>
              {t('地图底图')}
            </Typography>
            <FormControl>
              <RadioGroup
                value={basemapId}
                onChange={(e) => {
                  setBasemap(e.target.value)
                }}
              >
                {BASEMAPS.map((b) => (
                  <FormControlLabel
                    key={b.id}
                    value={b.id}
                    control={<Radio />}
                    label={
                      <span>
                        {b.label}
                        {b.note && (
                          <Typography component="span" variant="caption" color="text.secondary" sx={{ ml: 1 }}>
                            （{b.note}）
                          </Typography>
                        )}
                      </span>
                    }
                  />
                ))}
              </RadioGroup>
            </FormControl>

            <Box sx={{ mt: 2 }}>
              <TextField
                label={t('天地图 tk（仅天地图底图需要）')}
                value={tiandituKey}
                onChange={(e) => {
                  setTiandituKey(e.target.value)
                }}
                size="small"
                fullWidth
              />
            </Box>

            {current.needsKey === 'tianditu' && tiandituKey === '' && (
              <Alert severity="info" sx={{ mt: 2 }}>
                {t('未填写天地图 tk，已临时回退到 OpenStreetMap。前往 tianditu.gov.cn 免费申请后填入即可。')}
              </Alert>
            )}
            {current.system === 'gcj02' && (
              <Alert severity="success" sx={{ mt: 2 }}>
                {t('当前底图为 GCJ-02 坐标系，已自动对设备坐标纠偏。')}
              </Alert>
            )}
          </CardContent>
        </Card>

        <Typography variant="caption" color="text.secondary">
          {t('设置保存在本浏览器（localStorage）。OSM 与高德底图无需任何 key；Google 为非官方瓦片、国内通常不可访问。')}
        </Typography>
      </Stack>
    </Box>
  )
}
