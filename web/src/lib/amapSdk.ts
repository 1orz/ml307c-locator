import { load as loadAMapSdk } from '@amap/amap-jsapi-loader'
import { translate } from './i18n'

// Official AMap (高德) JS API 2.0. The key is public by design — it travels in the
// script URL and tile requests, so it CANNOT be hidden from the browser — but it is
// per-deployment, so it is injected at build time from VITE_AMAP_KEY (web/.env.local,
// not committed). Restrict abuse with a domain/IP allowlist on the key in the AMap console.
const AMAP_KEY = import.meta.env.VITE_AMAP_KEY ?? ''

// The security code is the real secret. In production it lives only on the server:
// Caddy proxies /_AMapService/* to AMap and injects the code ($AMAP_JSCODE), so it is
// never shipped to the browser. In dev there is no proxy, so it is read from
// VITE_AMAP_SECURITY_CODE (web/.env.local) — only inside the import.meta.env.DEV branch
// below, which is constant-folded out of production builds.

let pending: Promise<typeof AMap> | null = null

// loadAMap loads the SDK once (idempotent) and resolves with the typed AMap namespace.
// On failure the cached promise is cleared so a later call can retry — otherwise one
// transient network/SDK error would permanently break the AMap map until a full page
// reload.
export function loadAMap(): Promise<typeof AMap> {
  pending ??= (async () => {
    if (AMAP_KEY === '') throw new Error(translate('未配置高德地图 Key（VITE_AMAP_KEY）'))
    window._AMapSecurityConfig = import.meta.env.DEV
      ? { securityJsCode: import.meta.env.VITE_AMAP_SECURITY_CODE ?? '' }
      : { serviceHost: `${window.location.origin}/_AMapService` }
    await loadAMapSdk({ key: AMAP_KEY, version: '2.0', plugins: [] })
    return window.AMap
  })().catch((e: unknown) => {
    pending = null
    throw e
  })
  return pending
}
