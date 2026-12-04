import ExpandMoreIcon from '@mui/icons-material/ExpandMore'
import { Alert, AlertTitle, Box, Button, Collapse, Link, Typography } from '@mui/material'
import { useState } from 'react'
import { ApiError } from '../api/errors'
import { useT } from '../lib/i18n'

const CATEGORY_LABEL: Record<string, string> = {
  auth: '权限',
  validation: '请求',
  resource: '资源',
  device: '设备',
  upstream: '上游服务',
  internal: '服务器',
  network: '网络',
}

interface Props {
  error: unknown
  onRetry?: () => void
  sx?: object
}

// ErrorAlert renders a brief, user-facing message with an expandable "详情" panel
// exposing the machine code/name/category and technical detail. Works with any
// thrown value; ApiError unlocks the structured fields.
export default function ErrorAlert({ error, onRetry, sx }: Props) {
  const t = useT()
  const [open, setOpen] = useState(false)
  if (!error) return null

  const api = error instanceof ApiError ? error : null
  const message = error instanceof Error ? error.message : typeof error === 'string' ? error : t('请求失败')
  const hasDetail = !!api && (Boolean(api.detail) || api.code !== 0)

  return (
    <Alert severity="error" sx={sx}>
      <AlertTitle sx={{ mb: 0.25 }}>{message}</AlertTitle>
      {api && (
        <Typography variant="caption" color="text.secondary">
          {t(CATEGORY_LABEL[api.category] ?? api.category)}
          {api.code ? ` · ${api.kind}（${String(api.code)}）` : ''}
        </Typography>
      )}
      <Box sx={{ mt: 0.5, display: 'flex', gap: 1, alignItems: 'center' }}>
        {api?.retriable && onRetry && (
          <Button size="small" color="inherit" variant="outlined" onClick={onRetry}>
            {t('重试')}
          </Button>
        )}
        {hasDetail && (
          <Link
            component="button"
            type="button"
            variant="caption"
            underline="hover"
            onClick={() => { setOpen((v) => !v) }}
            sx={{ display: 'inline-flex', alignItems: 'center' }}
          >
            {t('详情')}
            <ExpandMoreIcon
              fontSize="inherit"
              sx={{ transition: 'transform .15s', transform: open ? 'rotate(180deg)' : 'none' }}
            />
          </Link>
        )}
      </Box>
      <Collapse in={open} unmountOnExit>
        <Box
          component="pre"
          sx={{
            mt: 1, p: 1, borderRadius: 1, bgcolor: 'action.hover',
            fontSize: 12, whiteSpace: 'pre-wrap', wordBreak: 'break-word', m: 0,
          }}
        >
          {api
            ? `code: ${String(api.code)}\nname: ${api.kind}\ncategory: ${api.category}\nhttp: ${String(api.httpStatus)}${api.detail ? `\ndetail: ${api.detail}` : ''}`
            : message}
        </Box>
      </Collapse>
    </Alert>
  )
}
