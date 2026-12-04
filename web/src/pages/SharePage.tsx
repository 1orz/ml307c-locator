import { Box, Chip, Paper, Stack, Typography } from '@mui/material'
import { useQuery } from '@tanstack/react-query'
import dayjs from 'dayjs'
import { useParams } from 'react-router-dom'
import { api } from '../api/client'
import MapView, { type MapMarker } from '../components/MapView'
import { useT } from '../lib/i18n'

const FIX_LABEL: Record<string, string> = { none: '无定位', '2d': '2D 卫星', '3d': '3D 卫星', lbs: '基站/WiFi' }

// SharePage is the public, no-login view opened from a share link (/s/:token).
export default function SharePage() {
  const t = useT()
  const { token } = useParams()
  const q = useQuery({
    queryKey: ['share', token],
    queryFn: () => api.publicShare(token ?? ''),
    enabled: token !== undefined && token !== '',
    refetchInterval: 30000,
    retry: false,
  })
  const d = q.data
  const markers: MapMarker[] =
    d?.lat != null && d.lon != null ? [{ sn: 'shared', lat: d.lat, lon: d.lon, label: d.name, online: d.online ?? false }] : []

  return (
    <Box sx={{ height: '100dvh', display: 'flex', flexDirection: 'column' }}>
      <Box sx={{ px: 2, py: 1.25, bgcolor: 'primary.main', color: 'primary.contrastText' }}>
        <Typography variant="h6" noWrap>{d?.name ?? t('位置分享')}</Typography>
      </Box>
      <Box sx={{ flexGrow: 1, position: 'relative' }}>
        {q.isError ? (
          <Stack sx={{ height: '100%', alignItems: 'center', justifyContent: 'center', p: 3 }}>
            <Typography color="text.secondary">{t('分享链接无效或已过期')}</Typography>
          </Stack>
        ) : (
          <>
            <MapView markers={markers} selected="shared" autoFit />
            {d && (
              <Paper elevation={3} sx={{ position: 'absolute', bottom: 12, left: 12, right: 12, maxWidth: 420, p: 1.5, opacity: 0.96 }}>
                <Stack direction="row" spacing={1} sx={{ alignItems: 'center', mb: 0.5 }}>
                  <Typography variant="subtitle2" sx={{ flexGrow: 1 }} noWrap>{d.name}</Typography>
                  <Chip size="small" color={d.online === true ? 'success' : 'default'} label={d.online === true ? t('在线') : t('离线')} />
                </Stack>
                {d.address != null && d.address !== '' && (
                  <Typography variant="body2" color="text.secondary">📍 {d.address}</Typography>
                )}
                <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mt: 0.5 }}>
                  {d.fix != null ? t(FIX_LABEL[d.fix] ?? d.fix) : '—'} · {t('更新')} {d.ts != null ? dayjs.unix(d.ts).format('MM-DD HH:mm:ss') : '—'}
                </Typography>
              </Paper>
            )}
          </>
        )}
      </Box>
    </Box>
  )
}
