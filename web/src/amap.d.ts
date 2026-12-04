/// <reference types="@amap/amap-jsapi-types" />

// AMap JS API 2.0 security config (set before the SDK script loads).
// Production uses serviceHost (server-side proxy injects the code); dev uses securityJsCode.
interface Window {
  _AMapSecurityConfig?: { securityJsCode?: string; serviceHost?: string }
}
