import { createTheme, type Theme } from '@mui/material/styles'

// Material 3-aligned theme factory: tonal primary, rounded shapes, light/dark palettes.
export function buildTheme(mode: 'light' | 'dark'): Theme {
  return createTheme({
    cssVariables: true,
    shape: { borderRadius: 16 },
    palette: {
      mode,
      primary: { main: mode === 'dark' ? '#aab4ff' : '#3b5bdb' },
      secondary: { main: mode === 'dark' ? '#c2c8f5' : '#5c6bc0' },
      success: { main: mode === 'dark' ? '#7bdf8a' : '#2e7d32' },
      error: { main: mode === 'dark' ? '#ff8a80' : '#c62828' },
      background:
        mode === 'dark'
          ? { default: '#101116', paper: '#181a21' }
          : { default: '#f6f7fb', paper: '#ffffff' },
    },
    typography: {
      fontFamily: 'Roboto, "Helvetica Neue", system-ui, "PingFang SC", "Microsoft YaHei", sans-serif',
      button: { textTransform: 'none', fontWeight: 600 },
    },
    components: {
      MuiButton: { defaultProps: { disableElevation: true } },
      MuiPaper: { styleOverrides: { root: { backgroundImage: 'none' } } },
    },
  })
}
