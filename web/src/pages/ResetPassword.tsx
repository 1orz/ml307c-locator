import { Alert, Box, Button, Card, CardContent, Stack, TextField, Typography } from '@mui/material'
import { useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { api } from '../api/client'
import { useT } from '../lib/i18n'

// ResetPassword is the public page opened from a password-reset email link (/reset?token=).
export default function ResetPassword() {
  const t = useT()
  const [sp] = useSearchParams()
  const nav = useNavigate()
  const token = sp.get('token') ?? ''
  const [pw, setPw] = useState('')
  const [pw2, setPw2] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [done, setDone] = useState(false)
  const [busy, setBusy] = useState(false)

  const submit = () => {
    setErr(null)
    if (pw.length < 8) { setErr(t('密码至少 8 位')); return }
    if (pw !== pw2) { setErr(t('两次输入的密码不一致')); return }
    setBusy(true)
    void api.resetPassword(token, pw)
      .then(() => { setDone(true) })
      .catch((e: unknown) => { setErr(e instanceof Error ? e.message : String(e)) })
      .finally(() => { setBusy(false) })
  }

  return (
    <Box sx={{ minHeight: '100dvh', display: 'flex', alignItems: 'center', justifyContent: 'center', p: 2 }}>
      <Card sx={{ width: '100%', maxWidth: 380 }}>
        <CardContent>
          <Typography variant="h6" sx={{ mb: 2 }}>{t('重置密码')}</Typography>
          {token === '' && <Alert severity="error">{t('链接无效或已过期')}</Alert>}
          {done ? (
            <Stack spacing={2}>
              <Alert severity="success">{t('密码已重置，请用新密码登录。')}</Alert>
              <Button variant="contained" onClick={() => { void nav('/login') }}>{t('去登录')}</Button>
            </Stack>
          ) : token !== '' && (
            <Stack spacing={2}>
              {err !== null && <Alert severity="error">{err}</Alert>}
              <TextField label={t('新密码')} type="password" size="small" value={pw} autoComplete="new-password"
                onChange={(e) => { setPw(e.target.value) }} />
              <TextField label={t('确认新密码')} type="password" size="small" value={pw2} autoComplete="new-password"
                onChange={(e) => { setPw2(e.target.value) }} />
              <Button variant="contained" disabled={busy} onClick={submit}>{t('重置密码')}</Button>
            </Stack>
          )}
        </CardContent>
      </Card>
    </Box>
  )
}
