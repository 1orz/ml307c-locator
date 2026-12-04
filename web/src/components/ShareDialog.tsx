import {
  Button,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  FormControl,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  TextField,
  Typography,
} from '@mui/material'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import dayjs from 'dayjs'
import { useState } from 'react'
import { api } from '../api/client'
import { useT } from '../lib/i18n'
import { useConfirm } from './ConfirmProvider'
import ErrorAlert from './ErrorAlert'

const ORIGIN = window.location.origin

export default function ShareDialog({ deviceId, name, onClose }: { deviceId: string; name: string; onClose: () => void }) {
  const qc = useQueryClient()
  const t = useT()
  const confirm = useConfirm()
  const [hours, setHours] = useState(24)
  const [copied, setCopied] = useState<string | null>(null)

  const shares = useQuery({ queryKey: ['shares', deviceId], queryFn: () => api.listShares(deviceId) })
  const invalidate = () => { void qc.invalidateQueries({ queryKey: ['shares', deviceId] }) }
  const create = useMutation({ mutationFn: () => api.createShare(deviceId, hours), onSuccess: invalidate })
  const revoke = useMutation({ mutationFn: (tok: string) => api.revokeShare(deviceId, tok), onSuccess: invalidate })

  const linkOf = (tok: string) => `${ORIGIN}/s/${tok}`
  const copy = (tok: string) => {
    void navigator.clipboard.writeText(linkOf(tok)).then(() => { setCopied(tok) }).catch(() => undefined)
  }

  const list = shares.data ?? []

  return (
    <Dialog open onClose={onClose} fullWidth maxWidth="sm">
      <DialogTitle>{t('分享')}「{name}」{t('的位置')}</DialogTitle>
      <DialogContent>
        <Stack spacing={2} sx={{ mt: 1 }}>
          <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
            <FormControl size="small" sx={{ minWidth: 120 }}>
              <InputLabel id="h-label">{t('有效期')}</InputLabel>
              <Select labelId="h-label" label={t('有效期')} value={String(hours)} onChange={(e) => { setHours(Number(e.target.value)) }}>
                <MenuItem value="24">{t('1 天')}</MenuItem>
                <MenuItem value="168">{t('7 天')}</MenuItem>
                <MenuItem value="720">{t('30 天')}</MenuItem>
              </Select>
            </FormControl>
            <Button variant="contained" disabled={create.isPending} onClick={() => { create.mutate() }}>{t('生成分享链接')}</Button>
          </Stack>
          <Typography variant="body2" color="text.secondary">
            {t('拿到链接的人无需登录即可查看该设备的实时位置（只读）；到期或撤销后自动失效。')}
          </Typography>
          {create.error ? <ErrorAlert error={create.error} /> : null}
          <Divider />
          <Typography variant="subtitle2">{t('有效链接')}</Typography>
          {list.length === 0 && <Typography variant="body2" color="text.secondary">{t('暂无有效分享。')}</Typography>}
          {list.map((sl) => (
            <Stack key={sl.token} spacing={0.25}>
              <Stack direction="row" spacing={1} sx={{ alignItems: 'center' }}>
                <TextField size="small" fullWidth value={linkOf(sl.token)} slotProps={{ input: { readOnly: true } }} />
                <Button size="small" onClick={() => { copy(sl.token) }}>{copied === sl.token ? t('已复制') : t('复制')}</Button>
                <Button size="small" color="error" disabled={revoke.isPending} onClick={() => {
                  void confirm({ title: t('撤销分享'), message: t('撤销后该链接立即失效，已持有链接的人将无法再查看。确定撤销？'), confirmText: t('撤销'), danger: true })
                    .then((ok) => { if (ok) revoke.mutate(sl.token) })
                }}>{t('撤销')}</Button>
              </Stack>
              <Typography variant="caption" color="text.secondary">{t('到期')} {dayjs(sl.expires_at).format('YYYY-MM-DD HH:mm')}</Typography>
            </Stack>
          ))}
        </Stack>
      </DialogContent>
      <DialogActions>
        <Button onClick={onClose}>{t('关闭')}</Button>
      </DialogActions>
    </Dialog>
  )
}
