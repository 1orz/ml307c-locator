import { useAuth } from '../store/auth'
import { ApiError, parseError } from './errors'
import type {
  Alert,
  AuditLog,
  AuthResp,
  Command,
  ConfigPush,
  ConfigState,
  Device,
  DeviceConfig,
  DeviceSummary,
  DeviceUpgrade,
  Discovered,
  FirmwareRelease,
  FirmwareVersion,
  Geofence,
  GeofenceSchedule,
  OtaResult,
  GeoPlace,
  Group,
  LbsLookup,
  Locinfo,
  LocateResp,
  NearbyDevice,
  NotifyChannel,
  NotifyChannelInput,
  Position,
  ShareLink,
  ShareView,
  Snapshot,
  Tenant,
  TrackPoint,
  User,
} from './types'

const BASE = '/api'

// Re-export so existing imports `{ ApiError } from '../api/client'` keep working.
export { ApiError } from './errors'

let refreshing: Promise<boolean> | null = null

async function doRefresh(): Promise<boolean> {
  const state = useAuth.getState()
  if (!state.refreshToken) {
    state.clear()
    return false
  }
  try {
    const res = await fetch(`${BASE}/auth/refresh`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ refresh_token: state.refreshToken }),
    })
    if (!res.ok) {
      state.clear()
      return false
    }
    const data = (await res.json()) as AuthResp
    useAuth.getState().setSession(data)
    return true
  } catch {
    state.clear()
    return false
  }
}

interface ReqInit {
  method?: string
  body?: unknown
  retry?: boolean
}

async function requestRaw(path: string, init: ReqInit): Promise<Response> {
  const headers = new Headers()
  const token = useAuth.getState().accessToken
  if (token) headers.set('Authorization', `Bearer ${token}`)
  if (init.body !== undefined) headers.set('Content-Type', 'application/json')

  let res: Response
  try {
    res = await fetch(BASE + path, {
      method: init.method ?? 'GET',
      headers,
      body: init.body === undefined ? undefined : JSON.stringify(init.body),
    })
  } catch (e) {
    throw ApiError.network(e) // request never reached the server
  }

  if (res.status === 401 && init.retry !== false) {
    refreshing ??= doRefresh()
    const ok = await refreshing
    refreshing = null
    if (ok) return requestRaw(path, { ...init, retry: false })
  }

  if (!res.ok) {
    let body: unknown = null
    try {
      body = await res.json()
    } catch {
      /* non-JSON error body */
    }
    throw parseError(body, res.status, res.statusText)
  }
  return res
}

async function request<T>(path: string, init: ReqInit = {}): Promise<T> {
  const res = await requestRaw(path, init)
  try {
    return (await res.json()) as T
  } catch (e) {
    // A 2xx with an empty/non-JSON body would otherwise reject with a raw SyntaxError
    // that no ErrorAlert can render; surface a proper ApiError instead.
    throw new ApiError(
      {
        code: 0, name: 'BAD_RESPONSE', category: 'internal',
        message: '服务器返回了无效的响应', detail: e instanceof Error ? e.message : String(e),
      },
      res.status,
    )
  }
}

async function requestVoid(path: string, init: ReqInit = {}): Promise<void> {
  await requestRaw(path, init)
}

interface ItemsResp<T> {
  items: T[] | null
}
interface TrackResp {
  downsample: string
  points: TrackPoint[] | null
}

export const api = {
  // Public: backend semantic version, for the sidebar "Backend: vX.Y.Z" line.
  version: () => request<{ version: string }>('/version'),
  login: (email: string, password: string) =>
    request<AuthResp>('/auth/login', { method: 'POST', body: { email, password }, retry: false }),
  logout: (refreshToken: string) =>
    requestVoid('/auth/logout', { method: 'POST', body: { refresh_token: refreshToken }, retry: false }),
  me: () => request<User>('/auth/me'),
  updateMe: (body: { name?: string; email?: string }) => request<User>('/auth/me', { method: 'PATCH', body }),
  changePassword: (oldPassword: string, newPassword: string) =>
    requestVoid('/auth/change-password', { method: 'POST', body: { old_password: oldPassword, new_password: newPassword } }),

  // Self-service password reset + invitations (forgot/reset/invite are unauthenticated).
  forgotPassword: (email: string) => requestVoid('/auth/forgot', { method: 'POST', body: { email }, retry: false }),
  resetPassword: (token: string, password: string) =>
    requestVoid('/auth/reset', { method: 'POST', body: { token, password }, retry: false }),
  getInvite: (token: string) => request<{ email: string; name: string; role: string }>(`/invite/${token}`, { retry: false }),
  acceptInvite: (token: string, name: string, password: string) =>
    request<User>(`/invite/${token}`, { method: 'POST', body: { name, password }, retry: false }),
  inviteUser: (body: { email: string; name?: string; role: string; tenant_id?: string }) =>
    request<{ link: string }>('/users/invite', { method: 'POST', body }),

  listDevices: async (): Promise<Device[]> => (await request<Device[] | null>('/devices')) ?? [],
  devicesPage: (params: { q?: string; online?: string; group?: string; sort?: string; dir?: string; limit: number; offset: number }) => {
    const sp = new URLSearchParams()
    if (params.q) sp.set('q', params.q)
    if (params.online) sp.set('online', params.online)
    if (params.group) sp.set('group', params.group)
    if (params.sort) sp.set('sort', params.sort)
    if (params.dir) sp.set('dir', params.dir)
    sp.set('limit', String(params.limit))
    sp.set('offset', String(params.offset))
    return request<{ items: Device[] | null; total: number }>(`/devices/page?${sp.toString()}`)
  },
  getDevice: (id: string) => request<Device>(`/devices/${id}`),
  createDevice: (body: Partial<Device> & { sn: string }) =>
    request<Device>('/devices', { method: 'POST', body }),
  updateDevice: (
    id: string,
    body: {
      name?: string; scenario?: string; imei?: string; group_id?: string
      owner?: string | null; contact?: string | null; plate?: string | null
      driver?: string | null; icon?: string | null; note?: string | null; sim_expiry?: string | null
    },
  ) => requestVoid(`/devices/${id}`, { method: 'PATCH', body }),
  deleteDevice: (id: string) => requestVoid(`/devices/${id}`, { method: 'DELETE' }),
  batchDevices: (action: string, deviceIds: string[]) =>
    request<{ results: OtaResult[] }>(`/devices/batch/${action}`, { method: 'POST', body: { device_ids: deviceIds } }),
  arm: (id: string) => request<{ armed: boolean }>(`/devices/${id}/arm`, { method: 'POST', body: {} }),
  disarm: (id: string) => request<{ armed: boolean }>(`/devices/${id}/disarm`, { method: 'POST', body: {} }),

  deviceSummary: () => request<DeviceSummary>('/devices/summary'),
  exportTrack: async (id: string, from: number, to: number, format: 'csv' | 'gpx' | 'kml'): Promise<string> => {
    const q = new URLSearchParams({ from: String(from), to: String(to), format })
    const res = await requestRaw(`/devices/${id}/track/export?${q.toString()}`, {})
    return res.text()
  },

  positions: async (cs = 'wgs84'): Promise<Position[]> =>
    (await request<ItemsResp<Position>>(`/positions?cs=${cs}`)).items ?? [],
  track: async (id: string, from: number, to: number, downsample = 'auto'): Promise<TrackPoint[]> => {
    const q = new URLSearchParams({ from: String(from), to: String(to), downsample, cs: 'wgs84' })
    return (await request<TrackResp>(`/devices/${id}/track?${q.toString()}`)).points ?? []
  },
  trackSnapped: async (id: string, from: number, to: number): Promise<[number, number][]> => {
    const q = new URLSearchParams({ from: String(from), to: String(to) })
    return (await request<{ points: [number, number][] | null }>(`/devices/${id}/track/snapped?${q.toString()}`)).points ?? []
  },
  nearest: async (lat: number, lon: number, radiusM: number): Promise<NearbyDevice[]> => {
    const q = new URLSearchParams({ lat: String(lat), lon: String(lon), radius_m: String(radiusM), cs: 'wgs84' })
    return (await request<ItemsResp<NearbyDevice>>(`/devices/nearest?${q.toString()}`)).items ?? []
  },

  getConfig: (id: string) => request<ConfigState>(`/devices/${id}/config`),
  configHistory: async (id: string): Promise<ConfigPush[]> =>
    (await request<{ items: ConfigPush[] | null }>(`/devices/${id}/config/history`)).items ?? [],
  putConfig: (id: string, body: Omit<DeviceConfig, 'ts'>) =>
    request<DeviceConfig>(`/devices/${id}/config`, { method: 'PUT', body }),
  listCommands: async (id: string): Promise<Command[]> =>
    (await request<{ items: Command[] | null }>(`/devices/${id}/commands`)).items ?? [],
  getLocinfo: async (id: string): Promise<Locinfo[]> =>
    (await request<{ items: Locinfo[] | null }>(`/devices/${id}/locinfo`)).items ?? [],
  listLbs: async (id: string, since?: number, until?: number, limit?: number): Promise<LbsLookup[]> => {
    const q = new URLSearchParams()
    if (since !== undefined) q.set('since', String(since))
    if (until !== undefined) q.set('until', String(until))
    if (limit !== undefined) q.set('limit', String(limit))
    const qs = q.toString()
    return (await request<{ items: LbsLookup[] | null }>(`/devices/${id}/lbs${qs ? `?${qs}` : ''}`)).items ?? []
  },
  // Latest 基站/WiFi fix per source, for the map's independent overlay layers.
  listDevicePositions: async (id: string): Promise<LbsLookup[]> =>
    (await request<{ items: LbsLookup[] | null }>(`/devices/${id}/positions`)).items ?? [],
  locate: (id: string, src?: 'cell' | 'wifi') =>
    request<LocateResp>(`/devices/${id}/locate${src ? `?src=${src}` : ''}`, { method: 'POST', body: {} }),
  getSnapshot: (id: string) => request<Snapshot>(`/devices/${id}/snapshot`),
  createShare: (id: string, hours: number) =>
    request<{ token: string; expires_at: string }>(`/devices/${id}/shares`, { method: 'POST', body: { hours } }),
  listShares: async (id: string): Promise<ShareLink[]> =>
    (await request<{ items: ShareLink[] | null }>(`/devices/${id}/shares`)).items ?? [],
  revokeShare: (id: string, token: string) => requestVoid(`/devices/${id}/shares/${token}`, { method: 'DELETE' }),
  // public (no auth): resolve a share token to the shared device's latest position
  publicShare: async (token: string): Promise<ShareView> => {
    const res = await fetch(`${BASE}/share/${token}`)
    if (!res.ok) throw new Error('分享链接无效或已过期')
    return (await res.json()) as ShareView
  },
  startTrackMode: (id: string, minutes = 10) =>
    request<{ until: number; loc: number }>(`/devices/${id}/track-mode`, { method: 'POST', body: { minutes } }),
  stopTrackMode: (id: string) =>
    request<{ ok: boolean }>(`/devices/${id}/track-mode/stop`, { method: 'POST', body: {} }),
  geoSearch: async (q: string): Promise<GeoPlace[]> =>
    (await request<{ items: GeoPlace[] | null }>(`/geo/search?q=${encodeURIComponent(q)}`)).items ?? [],
  sendCommand: (id: string, body: Record<string, unknown>) =>
    request<{ command_id: number; cmd: string }>(`/devices/${id}/commands`, { method: 'POST', body }),

  listUsers: async (): Promise<User[]> => (await request<User[] | null>('/users')) ?? [],
  createUser: (body: { email: string; password: string; name: string; role: string; tenant_id?: string }) =>
    request<User>('/users', { method: 'POST', body }),
  updateUser: (id: string, body: { name?: string; email?: string; role?: string; status?: string }) =>
    requestVoid(`/users/${id}`, { method: 'PATCH', body }),
  resetUserPassword: (id: string, newPassword: string) =>
    requestVoid(`/users/${id}/reset-password`, { method: 'POST', body: { new_password: newPassword } }),
  getUserDevices: async (id: string): Promise<string[]> =>
    (await request<{ items: string[] | null }>(`/users/${id}/devices`)).items ?? [],
  setUserDevices: (id: string, deviceIds: string[]) =>
    requestVoid(`/users/${id}/devices`, { method: 'PUT', body: { device_ids: deviceIds } }),
  deleteUser: (id: string) => requestVoid(`/users/${id}`, { method: 'DELETE' }),

  listAudit: async (limit = 200): Promise<AuditLog[]> =>
    (await request<{ items: AuditLog[] | null }>(`/audit?limit=${String(limit)}`)).items ?? [],

  listTenants: async (): Promise<Tenant[]> => (await request<Tenant[] | null>('/tenants')) ?? [],
  createTenant: (body: { name: string; plan?: string; max_devices?: number; max_users?: number }) =>
    request<Tenant>('/tenants', { method: 'POST', body }),
  updateTenant: (id: string, body: { name?: string; status?: string; plan?: string; max_devices?: number; max_users?: number }) =>
    requestVoid(`/tenants/${id}`, { method: 'PATCH', body }),
  deleteTenant: (id: string) => requestVoid(`/tenants/${id}`, { method: 'DELETE' }),

  listGroups: async (): Promise<Group[]> => (await request<Group[] | null>('/groups')) ?? [],
  createGroup: (name: string, tenantId?: string, parentId?: string) =>
    request<Group>('/groups', { method: 'POST', body: { name, tenant_id: tenantId, parent_id: parentId } }),
  updateGroup: (id: string, body: { name?: string; parent_id?: string | null }) =>
    requestVoid(`/groups/${id}`, { method: 'PATCH', body }),
  deleteGroup: (id: string) => requestVoid(`/groups/${id}`, { method: 'DELETE' }),

  listGeofences: async (): Promise<Geofence[]> => (await request<Geofence[] | null>('/geofences')) ?? [],
  geofencesForDevice: async (deviceId: string): Promise<Geofence[]> =>
    (await request<Geofence[] | null>(`/geofences?device=${deviceId}`)) ?? [],
  createGeofence: (body: {
    name: string
    kind: 'circle' | 'polygon'
    trigger: string
    tenant_id?: string
    device_id?: string
    group_id?: string
    center?: [number, number]
    radius_m?: number
    polygon?: [number, number][]
    dwell_s?: number
    schedule?: GeofenceSchedule | null
  }) => request<Geofence>('/geofences', { method: 'POST', body }),
  toggleGeofence: (id: string, enabled: boolean) =>
    request<{ enabled: boolean }>(`/geofences/${id}`, { method: 'PATCH', body: { enabled } }),
  deleteGeofence: (id: string) => requestVoid(`/geofences/${id}`, { method: 'DELETE' }),

  listAlerts: async (limit = 100): Promise<Alert[]> =>
    (await request<{ items: Alert[] | null }>(`/alerts?limit=${String(limit)}`)).items ?? [],
  alertsCount: () => request<{ open: number }>('/alerts/count'),
  ackAlert: (id: number) => requestVoid(`/alerts/${String(id)}/ack`, { method: 'POST' }),
  ackAllAlerts: () => request<{ cleared: number }>('/alerts/ack-all', { method: 'POST', body: {} }),
  patchAlert: (id: number, body: { note?: string; snooze_min?: number; assign_self?: boolean; unassign?: boolean }) =>
    requestVoid(`/alerts/${String(id)}`, { method: 'PATCH', body }),

  firmwareVersions: async (): Promise<FirmwareVersion[]> =>
    (await request<{ items: FirmwareVersion[] | null }>('/firmware/versions')).items ?? [],
  deviceUpgrades: async (): Promise<DeviceUpgrade[]> =>
    (await request<{ items: DeviceUpgrade[] | null }>('/firmware/devices')).items ?? [],
  firmwareReleases: async (): Promise<FirmwareRelease[]> =>
    (await request<{ items: FirmwareRelease[] | null }>('/firmware/releases')).items ?? [],
  createFirmwareRelease: (body: { version: string; model: string; url: string; md5?: string; note?: string }) =>
    request<{ id: string }>('/firmware/releases', { method: 'POST', body }),
  deleteFirmwareRelease: (id: string) => requestVoid(`/firmware/releases/${id}`, { method: 'DELETE' }),
  setDeviceModel: (id: string, model: string) =>
    request<{ ok: boolean }>(`/devices/${id}/model`, { method: 'POST', body: { model } }),
  setSeed: (id: string, enabled: boolean) =>
    request<{ ok: boolean; seed_enabled: boolean }>(`/devices/${id}/seed`, { method: 'POST', body: { enabled } }),
  otaDevice: (id: string, version: string) =>
    request<{ ok: boolean }>(`/devices/${id}/ota`, { method: 'POST', body: { version } }),
  otaBatch: (version: string, deviceIds: string[], opts?: { percent?: number; allow_downgrade?: boolean }) =>
    request<{ results: OtaResult[] }>('/firmware/ota', {
      method: 'POST',
      body: { version, device_ids: deviceIds, percent: opts?.percent, allow_downgrade: opts?.allow_downgrade },
    }),

  listNotifyChannels: async (): Promise<NotifyChannel[]> =>
    (await request<NotifyChannel[] | null>('/notify/channels')) ?? [],
  createNotifyChannel: (body: NotifyChannelInput) =>
    request<{ id: string }>('/notify/channels', { method: 'POST', body }),
  updateNotifyChannel: (id: string, body: NotifyChannelInput) =>
    requestVoid(`/notify/channels/${id}`, { method: 'PATCH', body }),
  deleteNotifyChannel: (id: string) => requestVoid(`/notify/channels/${id}`, { method: 'DELETE' }),
  testNotifyChannel: (id: string) => request<{ ok: boolean }>(`/notify/channels/${id}/test`, { method: 'POST', body: {} }),

  // Web Push (VAPID) subscription management.
  vapidKey: () => request<{ publicKey: string }>('/push/vapid'),
  subscribePush: (body: { endpoint: string; keys: { p256dh: string; auth: string } }) =>
    requestVoid('/push/subscribe', { method: 'POST', body }),
  unsubscribePush: (endpoint: string) => requestVoid('/push/unsubscribe', { method: 'POST', body: { endpoint } }),

  listDiscovered: async (): Promise<Discovered[]> =>
    (await request<{ items: Discovered[] | null }>('/discovered')).items ?? [],
  approveDiscovered: (sn: string, body: { tenant_id: string; name?: string; scenario?: string; group_id?: string }) =>
    request<Device>(`/discovered/${encodeURIComponent(sn)}/approve`, { method: 'POST', body }),
  ignoreDiscovered: (sn: string) => requestVoid(`/discovered/${encodeURIComponent(sn)}`, { method: 'DELETE' }),
}
