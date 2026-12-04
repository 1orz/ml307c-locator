import react from '@vitejs/plugin-react'
import { defineConfig } from 'vite'
import pkg from './package.json'

// Frontend semantic version, injected at build time from package.json → __APP_VERSION__.

// Dev server proxies API + WebSocket to the Go backend on :8080.
export default defineConfig({
  define: {
    __APP_VERSION__: JSON.stringify(pkg.version),
  },
  plugins: [react()],
  server: {
    proxy: {
      '/api': 'http://localhost:8080',
      '/ws': { target: 'ws://localhost:8080', ws: true },
    },
  },
})
