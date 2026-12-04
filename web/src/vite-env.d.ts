/// <reference types="vite/client" />

// Injected by Vite at build time (see vite.config.ts `define`).
declare const __APP_VERSION__: string

interface ImportMetaEnv {
  readonly VITE_TIANDITU_KEY?: string
  // AMap JS API key (public, per-deployment) and dev-only security code. See web/README.md.
  readonly VITE_AMAP_KEY?: string
  readonly VITE_AMAP_SECURITY_CODE?: string
}
interface ImportMeta {
  readonly env: ImportMetaEnv
}
