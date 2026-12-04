import { Box, Button, Stack, Typography } from '@mui/material'
import { Component, type ErrorInfo, type ReactNode } from 'react'
import { translate } from '../lib/i18n'

interface Props {
  children: ReactNode
}

interface State {
  error: Error | null
}

// Global error boundary: a render-time exception (map SDK init failure, malformed
// device data, …) shows a friendly recovery screen instead of a blank white page,
// which for a monitoring product is an operational incident.
export default class ErrorBoundary extends Component<Props, State> {
  state: State = { error: null }

  static getDerivedStateFromError(error: Error): State {
    return { error }
  }

  componentDidCatch(error: Error, info: ErrorInfo): void {
    // Surface for diagnostics; a real deployment would forward this to a reporter.
    console.error('UI render error:', error, info.componentStack)
  }

  private readonly handleReload = (): void => {
    window.location.reload()
  }

  private readonly handleHome = (): void => {
    window.location.assign('/')
  }

  render(): ReactNode {
    const { error } = this.state
    if (error === null) return this.props.children
    return (
      <Box sx={{ height: '100dvh', display: 'flex', alignItems: 'center', justifyContent: 'center', p: 3 }}>
        <Stack spacing={2} sx={{ maxWidth: 440, textAlign: 'center' }}>
          <Typography variant="h5">{translate('页面出错了')}</Typography>
          <Typography variant="body2" color="text.secondary">
            {translate('界面渲染时发生异常。可尝试刷新或返回首页；若持续出现，请联系管理员。')}
          </Typography>
          <Typography variant="caption" color="text.disabled" sx={{ wordBreak: 'break-word' }}>
            {error.message}
          </Typography>
          <Stack direction="row" spacing={1} sx={{ justifyContent: 'center' }}>
            <Button variant="contained" onClick={this.handleReload}>
              {translate('刷新')}
            </Button>
            <Button variant="outlined" onClick={this.handleHome}>
              {translate('返回首页')}
            </Button>
          </Stack>
        </Stack>
      </Box>
    )
  }
}
