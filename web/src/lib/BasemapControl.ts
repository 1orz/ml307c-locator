import type { IControl } from 'maplibre-gl'
import { BASEMAPS } from './basemaps'
import { useSettings } from '../store/settings'

// A MapLibre control (top-right, stacks with zoom/geolocate) that switches basemaps.
// It reads/writes the shared settings store, so it stays in sync with the Settings page.
export function createBasemapControl(): IControl {
  let container: HTMLDivElement | undefined
  let panel: HTMLDivElement | undefined

  const renderPanel = () => {
    if (!panel) return
    const activeId = useSettings.getState().basemapId
    panel.replaceChildren()
    for (const b of BASEMAPS) {
      const item = document.createElement('button')
      item.type = 'button'
      item.textContent = b.label
      item.style.cssText = [
        'display:block',
        'width:100%',
        'text-align:left',
        'padding:6px 12px',
        'border:0',
        'background:transparent',
        'cursor:pointer',
        'font-size:13px',
        'white-space:nowrap',
        b.id === activeId ? 'font-weight:700;color:#3b5bdb' : 'color:inherit',
      ].join(';')
      item.addEventListener('click', () => {
        useSettings.getState().setBasemap(b.id)
        renderPanel()
        if (panel) panel.style.display = 'none'
      })
      panel.appendChild(item)
    }
  }

  return {
    onAdd() {
      const el = document.createElement('div')
      el.className = 'maplibregl-ctrl maplibregl-ctrl-group'
      el.style.position = 'relative'

      const btn = document.createElement('button')
      btn.type = 'button'
      btn.title = '切换底图'
      btn.style.color = '#333' // MapLibre ctrl buttons stay white in dark mode; pin icon dark
      btn.innerHTML =
        '<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" ' +
        'stroke-linecap="round" stroke-linejoin="round" style="margin:4px"><polygon points="12 2 2 7 12 12 22 7 12 2"/>' +
        '<polyline points="2 17 12 22 22 17"/><polyline points="2 12 12 17 22 12"/></svg>'

      const pnl = document.createElement('div')
      pnl.style.cssText = [
        'position:absolute',
        'top:0',
        'right:36px',
        'background:#fff',
        'color:#222',
        'border-radius:6px',
        'box-shadow:0 1px 6px rgba(0,0,0,.3)',
        'padding:4px 0',
        'display:none',
        'z-index:1',
        'max-height:70vh',
        'overflow:auto',
      ].join(';')

      btn.addEventListener('click', () => {
        const open = pnl.style.display === 'none'
        if (open) renderPanel()
        pnl.style.display = open ? 'block' : 'none'
      })

      el.appendChild(btn)
      el.appendChild(pnl)
      container = el
      panel = pnl
      return el
    },
    onRemove() {
      container?.remove()
      container = undefined
      panel = undefined
    },
  }
}

// A "locate me" control. onClick is wired by MapView, which converts the GPS fix
// to the active basemap's coordinate system before placing/centering.
export function createLocateControl(onClick: () => void): IControl {
  let container: HTMLDivElement | undefined
  return {
    onAdd() {
      const el = document.createElement('div')
      el.className = 'maplibregl-ctrl maplibregl-ctrl-group'
      const btn = document.createElement('button')
      btn.type = 'button'
      btn.title = '回到我的位置'
      btn.style.color = '#333' // pin icon dark so it stays visible in dark mode
      btn.innerHTML =
        '<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" ' +
        'stroke-linecap="round" stroke-linejoin="round" style="margin:4px"><circle cx="12" cy="12" r="3"/>' +
        '<line x1="12" y1="2" x2="12" y2="5"/><line x1="12" y1="19" x2="12" y2="22"/>' +
        '<line x1="2" y1="12" x2="5" y2="12"/><line x1="19" y1="12" x2="22" y2="12"/></svg>'
      btn.addEventListener('click', onClick)
      el.appendChild(btn)
      container = el
      return el
    },
    onRemove() {
      container?.remove()
      container = undefined
    },
  }
}
