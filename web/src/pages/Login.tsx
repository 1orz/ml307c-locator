import { Alert, Box, Button, Card, CardContent, Dialog, DialogActions, DialogContent, DialogTitle, Link, Stack, TextField, Typography } from '@mui/material'
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { useNavigate } from 'react-router-dom'
import { ApiError, api } from '../api/client'
import { usePlatformName, useT } from '../lib/i18n'
import { useAuth } from '../store/auth'

export default function Login() {
  const navigate = useNavigate()
  const t = useT()
  const platformName = usePlatformName()
  const setSession = useAuth((s) => s.setSession)
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [forgotOpen, setForgotOpen] = useState(false)
  const [forgotEmail, setForgotEmail] = useState('')
  const [forgotSent, setForgotSent] = useState(false)

  const login = useMutation({
    mutationFn: () => api.login(email, password),
    onSuccess: (r) => {
      setSession(r)
      void navigate('/', { replace: true })
    },
  })

  const forgot = useMutation({
    mutationFn: () => api.forgotPassword(forgotEmail),
    onSuccess: () => { setForgotSent(true) },
  })

  const errMsg = login.error instanceof ApiError ? login.error.message : login.error ? t('login.failed') : null

  return (
    <Box sx={{ minHeight: '100vh', display: 'grid', placeItems: 'center', bgcolor: 'background.default' }}>
      <Card sx={{ width: 380, maxWidth: '90vw' }}>
        <CardContent>
          <Typography variant="h5" sx={{ mb: 0.5 }}>
            {platformName}
          </Typography>
          <Typography variant="body2" color="text.secondary" sx={{ mb: 3 }}>
            {t('login.subtitle')}
          </Typography>
          <form
            onSubmit={(e) => {
              e.preventDefault()
              login.mutate()
            }}
          >
            <Stack spacing={2}>
              {errMsg && <Alert severity="error">{errMsg}</Alert>}
              <TextField
                label={t('login.email')}
                type="email"
                value={email}
                onChange={(e) => {
                  setEmail(e.target.value)
                }}
                autoComplete="username"
                fullWidth
              />
              <TextField
                label={t('login.password')}
                type="password"
                value={password}
                onChange={(e) => {
                  setPassword(e.target.value)
                }}
                autoComplete="current-password"
                fullWidth
              />
              <Button type="submit" variant="contained" size="large" disabled={login.isPending}>
                {login.isPending ? t('login.submitting') : t('login.submit')}
              </Button>
              <Link component="button" type="button" variant="body2" underline="hover" sx={{ alignSelf: 'flex-end' }}
                onClick={() => { setForgotOpen(true); setForgotSent(false); setForgotEmail(email) }}>
                {t('忘记密码？')}
              </Link>
            </Stack>
          </form>
        </CardContent>
      </Card>

      <Dialog open={forgotOpen} onClose={() => { setForgotOpen(false) }} fullWidth maxWidth="xs">
        <DialogTitle>{t('找回密码')}</DialogTitle>
        <DialogContent>
          {forgotSent ? (
            <Alert severity="success" sx={{ mt: 1 }}>{t('若该邮箱存在，重置链接已发送，请查收邮件。')}</Alert>
          ) : (
            <TextField label={t('login.email')} type="email" size="small" fullWidth sx={{ mt: 1 }}
              value={forgotEmail} onChange={(e) => { setForgotEmail(e.target.value) }} />
          )}
        </DialogContent>
        <DialogActions>
          <Button onClick={() => { setForgotOpen(false) }}>{t('关闭')}</Button>
          {!forgotSent && (
            <Button variant="contained" disabled={forgotEmail === '' || forgot.isPending} onClick={() => { forgot.mutate() }}>
              {t('发送重置链接')}
            </Button>
          )}
        </DialogActions>
      </Dialog>
    </Box>
  )
}
