// API DTOs mirroring the Go backend JSON.

export type Role = 'superadmin' | 'admin' | 'operator' | 'viewer'

export interface User {
  id: string
  email: string
  name: string
  role: Role
  status?: string
  created_at?: string
  tenant_id?: string
}

export interface AuthResp {
  access_token: string
  expires_at: string
  refresh_token: string
  user: User
}

export interface Tenant {
  id: string
  name: string
  status: string
  plan?: string
  max_devices?: number
  max_users?: number
  device_count?: number
  user_count?: number
  created_at: string
}

export interface Device {
  id: string
  tenant_id: string
  group_id?: string
  sn: string
  imei?: string
  iccid?: string // SIM card id, auto-captured from telemetry
  name: string
  group_name?: string
  scenario?: string
  owner?: string
  contact?: string
  plate?: string
  driver?: string
  icon?: string
  note?: string
  sim_expiry?: string
  status: string
  model?: string // device variant, e.g. ML307A-GSLN
  topic_base?: string
  seed_enabled?: boolean // server-side AGNSS seed (refloc) injection on/off
  online: boolean
  armed: boolean
  last_seen_at?: string
  last_fix_ts?: string
  lat?: number
  lon?: number
  last_fix_type?: string
  last_battery?: number
  created_at: string
}

export interface Position {
  device_id: string
  sn: string
  name: string
  lat: number
  lon: number
  ts: string
  online: boolean
  fix?: string
  battery?: number
}

export interface TrackPoint {
  ts: number
  lat: number
  lon: number
  spd?: number
  cog?: number
  alt?: number // metres (raw points only)
  sat?: number // satellites used (raw points only)
  hdop?: number // horizontal dilution of precision (raw points only)
  fix?: string // 2d|3d|lbs (raw points only)
}

export interface NearbyDevice {
  device_id: string
  sn: string
  name: string
  distance_m: number
  lat: number
  lon: number
  online: boolean
}

export interface DeviceConfig {
  ts: number
  loc?: number
  status?: number
  move?: boolean
  agnss?: number
  pm?: number    // 省电策略 0=常连 1=占空比休眠 2=时段休眠
  wake?: number  // 占空比唤醒周期(s)
  w0?: number    // 时段休眠起(分钟/日, UTC)
  w1?: number    // 时段休眠止(分钟/日, UTC)
  log?: number   // 串口日志总开关 1=输出 0=静默
}

export interface ConfigState {
  desired: DeviceConfig | null
  reported: DeviceConfig | null
  confirmed?: boolean
}

export interface ConfigPush {
  id: number
  ts: number
  payload: Record<string, unknown>
  status: 'pending' | 'confirmed'
  pushed_at: string
  confirmed_at?: string
}

export interface Command {
  id: number
  cmd: string
  status: 'sent' | 'acked' | 'failed' | 'timeout'
  sent_at: string
  acked_at?: string
  ack_payload?: Record<string, unknown>
}

export interface Group {
  id: string
  name: string
  parent_id?: string
  device_count: number
  created_at: string
}

export interface Geofence {
  id: string
  name: string
  kind: 'circle' | 'polygon'
  trigger: 'enter' | 'exit' | 'both'
  enabled: boolean
  scope: 'device' | 'group' | 'tenant'
  device_id?: string
  group_id?: string
  center?: [number, number] // [lon,lat] WGS-84
  radius_m?: number
  polygon?: [number, number][] // [[lon,lat],...] WGS-84
  dwell_s?: number
  schedule?: GeofenceSchedule
  created_at: string
}

// Active-window schedule for a geofence (empty windows = always active).
export interface GeofenceSchedule {
  tz?: string
  windows: { days: number[]; start: string; end: string }[] // days 0=Sun..6=Sat, start/end "HH:MM"
}

export interface Locinfo {
  src: 'cell' | 'wifi'
  ts: number
  payload: Record<string, unknown>
  received_at: string
}

// One recorded 基站/WiFi positioning operation.
export interface LbsLookup {
  id: number
  src: string
  ok: boolean
  lat?: number
  lon?: number
  radius?: number
  scan_at?: string
  err?: string
  created_at: string
}

// Response of POST /devices/{id}/locate. Either a resolved fix (lat/lon set) or,
// for WiFi, an accepted-pending acknowledgement whose result arrives via the
// realtime stream tagged with the same `req`.
export interface LocateResp {
  lat?: number
  lon?: number
  radius?: number
  src: string
  at?: number
  req: string
  fresh?: boolean
  pending?: boolean
}

export interface Discovered {
  sn: string
  first_seen: string
  last_seen: string
  msg_count: number
  last_topic?: string
  lat?: number
  lon?: number
}

export interface Alert {
  id: number
  type: string
  severity: string
  device_id: string
  device_name: string
  geofence?: string
  lat?: number
  lon?: number
  ts: string
  state: string
  assignee?: string
  note?: string
  snooze_until?: string
}

// Live event pushed over the WebSocket.
export interface LiveEvent {
  ev: 'fix' | 'status' | 'alert'
  dev: string
  sn: string
  lat?: number
  lon?: number
  ts?: number
  cog?: number
  spd?: number
  alt?: number
  online: boolean
  fix?: string
  req?: string // correlation id echoed on a locate (WiFi/cell) result
  radius?: number // accuracy radius in metres for LBS fixes
  alert_id?: number
  alert_type?: string
  severity?: string
  msg?: string
}

// A time-limited read-only device-location share link.
export interface ShareLink {
  token: string
  expires_at: string
  created_at: string
}

// Public (unauthenticated) view of a shared device's latest position.
export interface ShareView {
  name: string
  lat?: number
  lon?: number
  ts?: number
  online?: boolean
  fix?: string
  address?: string
}

// One recorded mutating operation (audit trail).
export interface AuditLog {
  id: number
  actor: string
  method: string
  path: string
  status: number
  ip?: string
  ts: string
}

// Fleet-health KPI snapshot for the tenant.
export interface DeviceSummary {
  total: number
  online: number
  offline: number
  low_battery: number
  armed: number
  alerts_open: number
}

// A reported firmware version and how many devices run it (OTA rollout tracking).
export interface FirmwareVersion {
  version: string
  count: number
}

// A registered, uploadable firmware package (model-global registry).
export interface FirmwareRelease {
  id: string
  version: string
  model?: string // target device model, e.g. ML307A-GSLN (gates OTA)
  url: string
  md5?: string
  note?: string
  created_by?: string
  created_at: string
}

// A device's OTA-relevant state for the system-upgrade console.
export interface DeviceUpgrade {
  id: string
  name: string
  sn: string
  model?: string // device variant; only same-model releases are offered
  online: boolean
  last_seen_at?: string
  current_version?: string
  ota_target?: string
  ota_status?: string // sent | acked | failed | timeout
  ota_sent_at?: string
  ota_progress?: string // latest ota ack payload JSON (stage/pct) for live progress
}

// One device's outcome in a batch OTA push.
export interface OtaResult {
  id: string
  ok: boolean
  error?: string
}

export type NotifyChannelType = 'feishu' | 'webhook' | 'sms' | 'email' | 'webpush'

// An outbound alert notification channel (Feishu / webhook / SMS / email / web push).
export interface NotifyChannel {
  id: string
  name: string
  type: NotifyChannelType
  url: string
  min_severity: 'info' | 'warning' | 'critical'
  event_types?: string[]
  enabled: boolean
  has_secret: boolean
  config?: Record<string, unknown>
  quiet_start?: string
  quiet_end?: string
  quiet_tz?: string
  created_at: string
}

// Body for creating/updating a channel. On update, omit `secret` to keep the
// existing one; `tenant_id` is only used by superadmin on create.
export interface NotifyChannelInput {
  name: string
  type?: NotifyChannelType
  url: string
  secret?: string
  min_severity: 'info' | 'warning' | 'critical'
  event_types: string[]
  enabled: boolean
  config?: Record<string, unknown> | null
  quiet_start?: string
  quiet_end?: string
  quiet_tz?: string
  tenant_id?: string
}

// AMap POI search result (WGS-84), from the server-side geo search proxy.
export interface GeoPlace {
  name: string
  address: string
  lat: number
  lon: number
}

// Latest realtime telemetry for the map info bubble.
export interface Snapshot {
  ts?: number
  fix?: string
  lat?: number
  lon?: number
  alt?: number
  spd?: number
  cog?: number
  sat?: number
  hdop?: number
  online?: boolean
  battery?: number | null
  last_seen?: number | null // unix seconds of last contact (any message, incl. telemetry)
  rsrp?: number
  rssi?: number
  uptime?: number // seconds since boot
  fw?: string
  iccid?: string // SIM card identity from the latest telemetry
  imsi?: string
  msisdn?: string // SIM phone number (often empty on CN IoT cards)
  address?: string // reverse-geocoded address of the latest position
  track_until?: number // unix ts until which high-frequency tracking is active
  power_mode?: number // 当前运行档位: 0=P0 追踪 1=P1 在线待机 2=P2 长待机 3=P3 关机
  pm_profile?: number // 生效省电策略: 0=常连 1=占空比 2=时段
  wake?: number // 占空比唤醒周期(s)
  w0?: number // 时段休眠起(分钟/日, UTC)
  w1?: number // 时段休眠止(分钟/日, UTC)
  next_wake?: number // 休眠时的下次唤醒 unix 秒(服务端估算, 供倒计时)
  lpm?: number // 模组硬件进入低功耗累计次数(+MLPMENTER)，递增=真的在睡
}
