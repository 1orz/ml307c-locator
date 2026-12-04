// Web Push subscription helpers. The service worker (public/sw.js) is only
// registered in production builds, so these gracefully no-op elsewhere.
import { api } from '../api/client'

// urlBase64ToUint8Array decodes a base64url VAPID key into the byte array the
// PushManager expects as applicationServerKey.
function urlBase64ToUint8Array(base64: string): Uint8Array<ArrayBuffer> {
  const padding = '='.repeat((4 - (base64.length % 4)) % 4)
  const b64 = (base64 + padding).replace(/-/g, '+').replace(/_/g, '/')
  const raw = atob(b64)
  const buf = new ArrayBuffer(raw.length)
  const arr = new Uint8Array(buf)
  for (let i = 0; i < raw.length; i++) arr[i] = raw.charCodeAt(i)
  return arr
}

// pushSupported reports whether this browser can do Web Push at all.
export function pushSupported(): boolean {
  return 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window
}

// pushPermission returns the current Notification permission ('default'|'granted'|'denied').
export function pushPermission(): NotificationPermission {
  return pushSupported() ? Notification.permission : 'denied'
}

// isPushSubscribed reports whether this browser already has an active subscription.
export async function isPushSubscribed(): Promise<boolean> {
  if (!pushSupported()) return false
  const reg = await navigator.serviceWorker.getRegistration()
  if (!reg) return false
  const sub = await reg.pushManager.getSubscription()
  return sub !== null
}

// enablePush requests permission, subscribes via the VAPID key, and registers the
// subscription with the server. Throws a user-facing Error on failure.
export async function enablePush(): Promise<void> {
  if (!pushSupported()) throw new Error('此浏览器不支持推送通知')
  const reg = await navigator.serviceWorker.getRegistration()
  if (!reg) throw new Error('Service Worker 未就绪（需在 HTTPS 生产环境启用）')
  const perm = await Notification.requestPermission()
  if (perm !== 'granted') throw new Error('通知权限被拒绝，请在浏览器站点设置中允许通知')
  const { publicKey } = await api.vapidKey()
  if (!publicKey) throw new Error('服务器未配置推送（缺少 VAPID 密钥）')
  const sub = await reg.pushManager.subscribe({
    userVisibleOnly: true,
    applicationServerKey: urlBase64ToUint8Array(publicKey),
  })
  const json = sub.toJSON()
  const p256dh = json.keys?.p256dh
  const auth = json.keys?.auth
  if (json.endpoint === undefined || p256dh === undefined || auth === undefined) {
    throw new Error('订阅信息不完整')
  }
  await api.subscribePush({ endpoint: json.endpoint, keys: { p256dh, auth } })
}

// disablePush unsubscribes this browser locally and on the server.
export async function disablePush(): Promise<void> {
  if (!pushSupported()) return
  const reg = await navigator.serviceWorker.getRegistration()
  if (!reg) return
  const sub = await reg.pushManager.getSubscription()
  if (!sub) return
  await api.unsubscribePush(sub.endpoint)
  await sub.unsubscribe()
}
