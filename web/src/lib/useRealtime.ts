import { useCallback, useEffect, useRef } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { api } from '../api/client'
import type { LiveEvent } from '../api/types'
import { useAlerts } from '../store/alerts'
import { useLive } from '../store/live'
import { useLiveControl } from '../store/livectl'
import { useAuth } from '../store/auth'

// App-level realtime: one WebSocket feeds live positions + alert notifications.
// Mounted once (in Layout) so the alert bell works on every page.
//
// The socket auto-reconnects with exponential backoff and reconnects eagerly when
// the tab regains focus (the common mobile background→foreground stall). On every
// (re)connect it resyncs the positions snapshot + unread count so gaps during the
// disconnect are healed rather than left silently frozen.
const MAX_BACKOFF_MS = 30_000
const INITIAL_BACKOFF_MS = 1_000

export function useRealtime(): void {
  const token = useAuth((s) => s.accessToken)
  const qc = useQueryClient()
  const sockRef = useRef<WebSocket | null>(null)

  // Forward the current viewport filter to the server. Called on (re)connect and
  // whenever the map viewport changes; a null bbox restores the full tenant stream.
  const sendControl = useCallback(() => {
    const sock = sockRef.current
    if (sock?.readyState !== WebSocket.OPEN) return
    const bbox = useLiveControl.getState().bbox
    sock.send(JSON.stringify(bbox !== null ? { op: 'viewport', bbox } : { op: 'unsub' }))
  }, [])

  // Push viewport changes to the server as they happen.
  useEffect(() => useLiveControl.subscribe(sendControl), [sendControl])

  useEffect(() => {
    if (token === null) {
      useLive.getState().setConn('offline')
      return
    }

    let ws: WebSocket | null = null
    let backoff = INITIAL_BACKOFF_MS
    let reconnectTimer: number | undefined
    let stopped = false

    const refreshUnread = () => {
      void api
        .alertsCount()
        .then((r) => {
          useAlerts.getState().setUnread(r.open)
        })
        .catch(() => undefined)
    }

    const handle = (data: string) => {
      let ev: LiveEvent
      try {
        ev = JSON.parse(data) as LiveEvent
      } catch {
        return
      }
      if (ev.ev === 'alert') {
        useAlerts.getState().bump(ev.msg ?? '新告警')
        return
      }
      if (ev.ev === 'status') {
        useLive.getState().setOnline(ev.sn, ev.online, ev.fix)
        return
      }
      // ev.ev is narrowed to 'fix' here (alert/status returned above)
      const { lat, lon } = ev
      if (lat === undefined || lon === undefined) return
      // A manual 基站/WiFi locate (lbs fix tagged with a req) is an overlay layer, not
      // the device's position: don't bump the GPS marker. Note the arrival (so the
      // "扫描中…" hint can resolve) and refresh the per-source overlay from /positions.
      // Automatic LBS fallback (no req, no GNSS) still updates the marker as usual.
      if (ev.fix === 'lbs' && (ev.req ?? '') !== '') {
        useLive.getState().noteLbsFix(ev.sn, ev.req)
        void qc.invalidateQueries({ queryKey: ['device-positions', ev.dev] })
        return
      }
      useLive.getState().applyFix({
        sn: ev.sn,
        dev: ev.dev,
        lat,
        lon,
        cog: ev.cog,
        spd: ev.spd,
        alt: ev.alt,
        ts: ev.ts,
        fix: ev.fix,
        online: ev.online,
        req: ev.req,
        radius: ev.radius,
      })
    }

    const connect = () => {
      if (stopped) return
      useLive.getState().setConn(backoff === INITIAL_BACKOFF_MS ? 'connecting' : 'reconnecting')
      const proto = window.location.protocol === 'https:' ? 'wss' : 'ws'
      const sock = new WebSocket(`${proto}://${window.location.host}/ws?access_token=${token}`)
      ws = sock
      sockRef.current = sock

      sock.onopen = () => {
        backoff = INITIAL_BACKOFF_MS
        useLive.getState().setConn('open')
        // resync anything missed while disconnected
        void qc.invalidateQueries({ queryKey: ['positions'] })
        refreshUnread()
        sendControl() // re-apply the current viewport filter after (re)connect
      }
      sock.onmessage = (e: MessageEvent<string>) => {
        handle(e.data)
      }
      sock.onerror = () => {
        sock.close()
      }
      sock.onclose = () => {
        if (stopped) return
        useLive.getState().setConn('reconnecting')
        reconnectTimer = window.setTimeout(connect, backoff)
        backoff = Math.min(backoff * 2, MAX_BACKOFF_MS)
      }
    }

    // Reconnect immediately when the tab becomes visible again (backoff may be mid-wait).
    const onVisible = () => {
      if (document.visibilityState !== 'visible') return
      if (ws === null || ws.readyState === WebSocket.CLOSED || ws.readyState === WebSocket.CLOSING) {
        if (reconnectTimer !== undefined) window.clearTimeout(reconnectTimer)
        backoff = INITIAL_BACKOFF_MS
        connect()
      }
    }
    document.addEventListener('visibilitychange', onVisible)

    connect()

    return () => {
      stopped = true
      document.removeEventListener('visibilitychange', onVisible)
      if (reconnectTimer !== undefined) window.clearTimeout(reconnectTimer)
      if (ws !== null) {
        ws.onclose = null
        ws.close()
      }
      sockRef.current = null
      useLive.getState().setConn('offline')
    }
  }, [token, qc, sendControl])
}
