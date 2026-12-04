import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import App from './App'

const el = document.getElementById('root')
if (!el) throw new Error('root element not found')

createRoot(el).render(
  <StrictMode>
    <App />
  </StrictMode>,
)

// Register the PWA service worker (offline shell + installable). Production only,
// so dev/HMR isn't served stale assets from the cache.
if (import.meta.env.PROD && 'serviceWorker' in navigator) {
  window.addEventListener('load', () => {
    void navigator.serviceWorker.register('/sw.js').catch(() => undefined)
  })
}
