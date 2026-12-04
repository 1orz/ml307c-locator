import { create } from 'zustand'

export interface LivePos {
  sn: string
  dev: string
  lat: number
  lon: number
  cog?: number
  spd?: number
  alt?: number
  ts?: number
  fix?: string
  online: boolean
  req?: string // correlation id of the locate request that produced this fix (WiFi/cell)
  radius?: number // accuracy radius in metres for LBS (基站/WiFi) fixes
}

// Realtime WebSocket connection state, surfaced in the top bar so users can tell
// whether the live map is actually flowing or has silently stalled.
export type ConnState = 'connecting' | 'open' | 'reconnecting' | 'offline'

const MAX_TRAIL = 120 // rolling live-trail length per device

interface LiveState {
  positions: Record<string, LivePos>
  trails: Record<string, [number, number][]> // sn -> WGS-84 [lon,lat] recent path
  // Last manual 基站/WiFi locate result seen on the live stream, keyed by sn. Kept
  // OUT of `positions` so a 基站/WiFi fix never bumps the GPS marker; used only to
  // detect that a pending WiFi locate (matched by req) has landed.
  lbsEvents: Record<string, { req?: string }>
  conn: ConnState
  applyFix: (p: LivePos) => void
  noteLbsFix: (sn: string, req?: string) => void
  setOnline: (sn: string, online: boolean, fix?: string) => void
  setConn: (c: ConnState) => void
}

// Live positions fed by the app-level WebSocket (see useRealtime).
export const useLive = create<LiveState>((set) => ({
  positions: {},
  trails: {},
  lbsEvents: {},
  conn: 'offline',
  applyFix: (p) => {
    set((s) => {
      const prev = s.trails[p.sn] ?? []
      const last = prev[prev.length - 1]
      // skip duplicate consecutive points
      let isDup = false
      if (last !== undefined) isDup = last[0] === p.lon && last[1] === p.lat
      const next = isDup ? prev : [...prev, [p.lon, p.lat] as [number, number]].slice(-MAX_TRAIL)
      return { positions: { ...s.positions, [p.sn]: p }, trails: { ...s.trails, [p.sn]: next } }
    })
  },
  // noteLbsFix records that a manual 基站/WiFi locate result (tagged with req) landed
  // on the live stream, so the UI can flip its "扫描中…" hint to "已获取" and refresh
  // the overlay — without moving the device's GPS marker.
  noteLbsFix: (sn, req) => {
    set((s) => ({ lbsEvents: { ...s.lbsEvents, [sn]: { req } } }))
  },
  // setOnline updates a device's online flag (and current GNSS fix, when the status
  // event carries one) from a realtime presence event — so the marker greys out and
  // the "no fix" state show immediately instead of waiting for the 30s poll.
  setOnline: (sn, online, fix) => {
    set((s) => {
      const cur = s.positions[sn]
      if (cur === undefined) return s
      if (cur.online === online && (fix === undefined || cur.fix === fix)) return s
      return { positions: { ...s.positions, [sn]: { ...cur, online, ...(fix !== undefined ? { fix } : {}) } } }
    })
  },
  setConn: (c) => {
    set({ conn: c })
  },
}))
