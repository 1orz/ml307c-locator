import { CssBaseline, ThemeProvider, useMediaQuery } from '@mui/material'
import { LocalizationProvider } from '@mui/x-date-pickers'
import { AdapterDayjs } from '@mui/x-date-pickers/AdapterDayjs'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useEffect, useMemo, type JSX } from 'react'
import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom'
import { ConfirmProvider } from './components/ConfirmProvider'
import ErrorBoundary from './components/ErrorBoundary'
import Layout from './components/Layout'
import Alerts from './pages/Alerts'
import Audit from './pages/Audit'
import Dashboard from './pages/Dashboard'
import Devices from './pages/Devices'
import Firmware from './pages/Firmware'
import Geofences from './pages/Geofences'
import History from './pages/History'
import AcceptInvite from './pages/AcceptInvite'
import Login from './pages/Login'
import Notify from './pages/Notify'
import ResetPassword from './pages/ResetPassword'
import SharePage from './pages/SharePage'
import Settings from './pages/Settings'
import Tenants from './pages/Tenants'
import Users from './pages/Users'
import { usePlatformName } from './lib/i18n'
import { useAuth } from './store/auth'
import { useSettings } from './store/settings'
import { buildTheme } from './theme'

const qc = new QueryClient({
  defaultOptions: { queries: { refetchOnWindowFocus: false, retry: 1 } },
})

function RequireAuth({ children }: { children: JSX.Element }) {
  const token = useAuth((s) => s.accessToken)
  if (!token) return <Navigate to="/login" replace />
  return children
}

export default function App() {
  const themeMode = useSettings((s) => s.themeMode)
  const prefersDark = useMediaQuery('(prefers-color-scheme: dark)')
  const mode = themeMode === 'system' ? (prefersDark ? 'dark' : 'light') : themeMode
  const theme = useMemo(() => buildTheme(mode), [mode])

  // Browser tab title follows the (customizable) platform name.
  const platformName = usePlatformName()
  useEffect(() => { document.title = platformName }, [platformName])

  return (
    <ThemeProvider theme={theme}>
      <CssBaseline />
      <ErrorBoundary>
      <QueryClientProvider client={qc}>
        <LocalizationProvider dateAdapter={AdapterDayjs}>
          <ConfirmProvider>
            <BrowserRouter>
            <Routes>
              <Route path="/login" element={<Login />} />
              <Route path="/reset" element={<ResetPassword />} />
              <Route path="/invite" element={<AcceptInvite />} />
              <Route path="/s/:token" element={<SharePage />} />
              <Route
                path="/"
                element={
                  <RequireAuth>
                    <Layout />
                  </RequireAuth>
                }
              >
                <Route index element={<Dashboard />} />
                <Route path="history" element={<History />} />
                <Route path="geofences" element={<Geofences />} />
                <Route path="alerts" element={<Alerts />} />
                <Route path="notify" element={<Notify />} />
                <Route path="devices" element={<Devices />} />
                <Route path="firmware" element={<Firmware />} />
                <Route path="users" element={<Users />} />
                <Route path="audit" element={<Audit />} />
                <Route path="tenants" element={<Tenants />} />
                <Route path="settings" element={<Settings />} />
              </Route>
              <Route path="*" element={<Navigate to="/" replace />} />
            </Routes>
            </BrowserRouter>
          </ConfirmProvider>
        </LocalizationProvider>
      </QueryClientProvider>
      </ErrorBoundary>
    </ThemeProvider>
  )
}
