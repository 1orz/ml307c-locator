import Brightness4Icon from '@mui/icons-material/Brightness4'
import Brightness7Icon from '@mui/icons-material/Brightness7'
import BusinessIcon from '@mui/icons-material/Business'
import CampaignIcon from '@mui/icons-material/Campaign'
import DevicesIcon from '@mui/icons-material/DevicesOther'
import FenceIcon from '@mui/icons-material/Fence'
import HistoryIcon from '@mui/icons-material/History'
import LogoutIcon from '@mui/icons-material/Logout'
import MapIcon from '@mui/icons-material/Map'
import MenuIcon from '@mui/icons-material/Menu'
import NotificationsIcon from '@mui/icons-material/Notifications'
import PeopleIcon from '@mui/icons-material/People'
import ReceiptLongIcon from '@mui/icons-material/ReceiptLong'
import SettingsIcon from '@mui/icons-material/Settings'
import SystemUpdateAltIcon from '@mui/icons-material/SystemUpdateAlt'
import WarningIcon from '@mui/icons-material/WarningAmber'
import {
  Alert,
  AppBar,
  Badge,
  Box,
  Chip,
  Drawer,
  IconButton,
  List,
  ListItemButton,
  ListItemIcon,
  ListItemText,
  Snackbar,
  Toolbar,
  Tooltip,
  Typography,
  useMediaQuery,
  useTheme,
} from '@mui/material'
import { useQuery } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { Outlet, useLocation, useNavigate } from 'react-router-dom'
import { api } from '../api/client'
import type { Role } from '../api/types'
import Onboarding from './Onboarding'
import { usePlatformName, useT } from '../lib/i18n'
import { FRONTEND_VERSION } from '../lib/version'
import { useRealtime } from '../lib/useRealtime'
import { useAlerts } from '../store/alerts'
import { useAuth } from '../store/auth'
import { useLive } from '../store/live'
import { useSettings } from '../store/settings'

const DRAWER_WIDTH = 240

interface NavItem {
  to: string
  label: string
  icon: ReactNode
  roles?: Role[]
}

const NAV: NavItem[] = [
  { to: '/', label: 'nav.map', icon: <MapIcon /> },
  { to: '/history', label: 'nav.history', icon: <HistoryIcon /> },
  { to: '/geofences', label: 'nav.geofences', icon: <FenceIcon /> },
  { to: '/alerts', label: 'nav.alerts', icon: <WarningIcon /> },
  { to: '/notify', label: 'nav.notify', icon: <CampaignIcon />, roles: ['superadmin', 'admin'] },
  { to: '/devices', label: 'nav.devices', icon: <DevicesIcon /> },
  { to: '/firmware', label: 'nav.firmware', icon: <SystemUpdateAltIcon />, roles: ['superadmin', 'admin', 'operator'] },
  { to: '/users', label: 'nav.users', icon: <PeopleIcon />, roles: ['superadmin', 'admin'] },
  { to: '/audit', label: 'nav.audit', icon: <ReceiptLongIcon />, roles: ['superadmin', 'admin'] },
  { to: '/tenants', label: 'nav.tenants', icon: <BusinessIcon />, roles: ['superadmin'] },
  { to: '/settings', label: 'nav.settings', icon: <SettingsIcon /> },
]

export default function Layout() {
  const navigate = useNavigate()
  const location = useLocation()
  const theme = useTheme()
  const isMobile = useMediaQuery(theme.breakpoints.down('md'))
  const [mobileOpen, setMobileOpen] = useState(false)

  const user = useAuth((s) => s.user)
  const clear = useAuth((s) => s.clear)
  const setThemeMode = useSettings((s) => s.setThemeMode)
  const isDark = theme.palette.mode === 'dark'
  const unread = useAlerts((s) => s.unread)
  const toast = useAlerts((s) => s.toast)
  const clearToast = useAlerts((s) => s.clearToast)
  const conn = useLive((s) => s.conn)
  const t = useT()
  const platformName = usePlatformName()
  // Backend version for the sidebar footer (public endpoint; fetched once).
  const backendVersion = useQuery({ queryKey: ['version'], queryFn: () => api.version(), staleTime: Infinity }).data?.version
  const connColor = conn === 'open' ? '#66bb6a' : conn === 'offline' ? '#bdbdbd' : '#ffa726'
  const connLabel = conn === 'open' ? t('conn.open') : conn === 'offline' ? t('conn.offline') : t('conn.reconnecting')

  useRealtime()

  const role = user?.role
  const items = NAV.filter((n) => !n.roles || (role !== undefined && n.roles.includes(role)))
  const displayName = user ? (user.name !== '' ? user.name : user.email) : ''

  const go = (to: string) => {
    void navigate(to)
    setMobileOpen(false)
  }

  const logout = () => {
    const { refreshToken } = useAuth.getState()
    if (refreshToken) void api.logout(refreshToken).catch(() => undefined)
    clear()
    void navigate('/login', { replace: true })
  }

  const drawerContent = (
    <Box sx={{ display: 'flex', flexDirection: 'column', height: '100%' }}>
      <Toolbar />
      <List sx={{ flexGrow: 1, overflowY: 'auto' }}>
        {items.map((n) => {
          const active = n.to === '/' ? location.pathname === '/' : location.pathname.startsWith(n.to)
          return (
            <ListItemButton
              key={n.to}
              selected={active}
              onClick={() => {
                go(n.to)
              }}
            >
              <ListItemIcon>{n.icon}</ListItemIcon>
              <ListItemText primary={t(n.label)} />
            </ListItemButton>
          )
        })}
      </List>
      {/* version footer: frontend build version + backend endpoint version */}
      <Box sx={{ px: 2, py: 1.25, borderTop: 1, borderColor: 'divider' }}>
        <Typography variant="caption" color="text.secondary" sx={{ display: 'block', fontVariantNumeric: 'tabular-nums' }}>
          Frontend: v{FRONTEND_VERSION}
        </Typography>
        <Typography variant="caption" color="text.secondary" sx={{ display: 'block', fontVariantNumeric: 'tabular-nums' }}>
          Backend: {backendVersion != null ? `v${backendVersion}` : '—'}
        </Typography>
      </Box>
    </Box>
  )

  return (
    <Box sx={{ display: 'flex', height: '100dvh', overflow: 'hidden' }}>
      <AppBar position="fixed" sx={{ zIndex: (t) => t.zIndex.drawer + 1 }}>
        <Toolbar>
          {isMobile && (
            <IconButton
              color="inherit"
              edge="start"
              sx={{ mr: 1 }}
              onClick={() => {
                setMobileOpen((v) => !v)
              }}
            >
              <MenuIcon />
            </IconButton>
          )}
          <Box sx={{ flexGrow: 1, minWidth: 0, display: 'flex', alignItems: 'center', gap: 1 }}>
            <Typography variant="h6" noWrap>
              {platformName}
            </Typography>
            {/* product version badge — the frontend build version */}
            <Chip
              size="small"
              label={`v${FRONTEND_VERSION}`}
              sx={{
                height: 20, flexShrink: 0, color: 'inherit',
                bgcolor: 'rgba(255,255,255,0.22)',
                '& .MuiChip-label': { px: 0.75, fontSize: 11, fontWeight: 600 },
              }}
            />
          </Box>
          {!isMobile && (
            <Typography variant="body2" sx={{ mr: 1, opacity: 0.85 }}>
              {displayName} · {role}
            </Typography>
          )}
          <Tooltip title={connLabel}>
            <Box
              sx={{ width: 10, height: 10, borderRadius: '50%', bgcolor: connColor, mr: 1.5, flexShrink: 0 }}
            />
          </Tooltip>
          <Tooltip title={t('common.alerts')}>
            <IconButton
              color="inherit"
              onClick={() => {
                void navigate('/alerts')
              }}
            >
              <Badge badgeContent={unread} color="error" max={99}>
                <NotificationsIcon />
              </Badge>
            </IconButton>
          </Tooltip>
          <Tooltip title={isDark ? t('theme.toLight') : t('theme.toDark')}>
            <IconButton
              color="inherit"
              onClick={() => {
                setThemeMode(isDark ? 'light' : 'dark')
              }}
            >
              {isDark ? <Brightness7Icon /> : <Brightness4Icon />}
            </IconButton>
          </Tooltip>
          <Tooltip title={t('common.logout')}>
            <IconButton color="inherit" onClick={logout}>
              <LogoutIcon />
            </IconButton>
          </Tooltip>
        </Toolbar>
      </AppBar>

      {isMobile ? (
        <Drawer
          variant="temporary"
          open={mobileOpen}
          onClose={() => {
            setMobileOpen(false)
          }}
          ModalProps={{ keepMounted: true }}
          sx={{ '& .MuiDrawer-paper': { width: DRAWER_WIDTH } }}
        >
          {drawerContent}
        </Drawer>
      ) : (
        <Drawer
          variant="permanent"
          sx={{
            width: DRAWER_WIDTH,
            flexShrink: 0,
            '& .MuiDrawer-paper': { width: DRAWER_WIDTH, boxSizing: 'border-box' },
          }}
        >
          {drawerContent}
        </Drawer>
      )}

      <Box component="main" sx={{ flexGrow: 1, minWidth: 0, height: '100dvh', display: 'flex', flexDirection: 'column' }}>
        <Toolbar /> {/* spacer matching the fixed AppBar height (responsive 56/64px) */}
        <Box sx={{ flexGrow: 1, minHeight: 0, overflow: 'hidden' }}>
          <Outlet />
        </Box>
      </Box>
      <Onboarding />

      <Snackbar
        open={toast !== null}
        autoHideDuration={6000}
        onClose={clearToast}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}
      >
        <Alert severity="warning" variant="filled" onClose={clearToast}>
          {toast}
        </Alert>
      </Snackbar>
    </Box>
  )
}
