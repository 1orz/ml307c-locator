import { Alert, Box, Button, Card, CardContent, Stack, TextField, Typography } from '@mui/material'
import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate, useSearchParams } from 'react-router-dom'
import { api } from '../api/client'
import { useT } from '../lib/i18n'

// AcceptInvite is the public page opened from an invitation email link (/invite?token=).
export default function AcceptInvite() {
  const t = useT()
  const [sp] = useSearchParams()
  const nav = useNavigate()
  const token = sp.get('token') ?? ''
  const invite = useQuery({
    queryKey: ['invite', token],
    queryFn: () => api.getInvite(token),
    enabled: token !== '',
    retry: false,
  })
  const [name, setName] = useState('')
  const [pw, setPw] = useState('')
  const [err, setErr] = useState<string | null>(null)
  const [done, setDone] = useState(false)
  const [busy, setBusy] = useState(false)

  const submit = () => {
    setErr(null)
    if (pw.length < 8) { setErr(t('密码至少 8 位')); return }
    setBusy(true)
    void api.acceptInvite(token, name, pw)
      .then(() => { setDone(true) })
      .catch((e: unknown) => { setErr(e instanceof Error ? e.message : String(e)) })
      .finally(() => { setBusy(false) })
  }

  return (
    <Box sx={{ minHeight: '100dvh', display: 'flex', alignItems: 'center', justifyContent: 'center', p: 2 }}>
      <Card sx={{ width: '100%', maxWidth: 380 }}>
        <CardContent>
          <Typography variant="h6" sx={{ mb: 2 }}>{t('激活账号')}</Typography>
          {(token === '' || invite.isError) && <Alert severity="error">{t('邀请无效或已过期')}</Alert>}
          {done ? (
            <Stack spacing={2}>
              <Alert severity="success">{t('账号已激活，请登录。')}</Alert>
              <Button variant="contained" onClick={() => { void nav('/login') }}>{t('去登录')}</Button>
            </Stack>
          ) : invite.data && (
            <Stack spacing={2}>
              <Typography variant="body2" color="text.secondary">{invite.data.email}</Typography>
              {err !== null && <Alert severity="error">{err}</Alert>}
              <TextField label={t('显示名称')} size="small" value={name} onChange={(e) => { setName(e.target.value) }} />
              <TextField label={t('设置密码')} type="password" size="small" value={pw} autoComplete="new-password"
                onChange={(e) => { setPw(e.target.value) }} />
              <Button variant="contained" disabled={busy} onClick={submit}>{t('激活并登录')}</Button>
            </Stack>
          )}
        </CardContent>
      </Card>
    </Box>
  )
}
