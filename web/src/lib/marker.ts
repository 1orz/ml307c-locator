// Shared device-marker DOM element used by both map engines (MapLibre + AMap).
// A coloured dot plus an optional heading arrow that rotates to the course (cog).

export interface MarkerVisual {
  online: boolean
  selected: boolean
  cog?: number // course over ground, degrees from north; omitted = no arrow
  label?: string
  color?: string // stable per-device identity colour (see lib/deviceColor)
}

const DEFAULT_MARKER_COLOR = '#2a78d6'

export function createDeviceMarkerEl(onClick?: () => void): HTMLDivElement {
  const wrap = document.createElement('div')
  wrap.style.cssText = 'position:relative;width:18px;height:18px;cursor:pointer'
  // Inner rotation layer. The heading arrow rotates by transforming THIS element,
  // never `wrap`: maplibre-gl positions the marker by writing `wrap.style.transform`
  // (translate), so rotating `wrap` here would clobber maplibre's translate and make
  // the dot jump to the map's top-left corner on every live update. AMap places `wrap`
  // as content inside its own container, so rotating the inner layer works there too.
  const rot = document.createElement('div')
  rot.dataset.role = 'rot'
  rot.style.cssText = 'position:absolute;inset:0;transform-origin:center'
  // transform-origin defaults to centre, so rotating `rot` swings the arrow
  // around the dot to point in the heading direction.
  const arrow = document.createElement('div')
  arrow.dataset.role = 'arrow'
  arrow.style.cssText = [
    'position:absolute',
    'top:-6px',
    'left:50%',
    'margin-left:-5px',
    'width:0',
    'height:0',
    'border-left:5px solid transparent',
    'border-right:5px solid transparent',
    'display:none',
  ].join(';')
  const dot = document.createElement('div')
  dot.dataset.role = 'dot'
  dot.style.cssText = [
    'position:absolute',
    'top:1px',
    'left:1px',
    'width:16px',
    'height:16px',
    'box-sizing:border-box',
    'border-radius:50%',
    'box-shadow:0 1px 4px rgba(0,0,0,.4)',
  ].join(';')
  rot.appendChild(arrow)
  rot.appendChild(dot)
  wrap.appendChild(rot)
  if (onClick) wrap.addEventListener('click', onClick)
  return wrap
}

export function updateDeviceMarkerEl(wrap: HTMLDivElement, v: MarkerVisual): void {
  const dev = v.color ?? DEFAULT_MARKER_COLOR // per-device identity colour (dot + arrow)
  const ring = v.online ? '#fff' : '#cfcfcf' // white ring online, grey ring offline
  const rot = wrap.querySelector<HTMLDivElement>('[data-role="rot"]')
  const dot = wrap.querySelector<HTMLDivElement>('[data-role="dot"]')
  const arrow = wrap.querySelector<HTMLDivElement>('[data-role="arrow"]')
  // Online/offline is shown by opacity, so a device keeps its identity colour even
  // when offline. Selection is a same-hue halo around the white ring — obvious for
  // any device colour and never clashing with another device's hue.
  wrap.style.opacity = v.online ? '1' : '0.55'
  if (dot) {
    dot.style.background = dev
    dot.style.border = `3px solid ${ring}`
    dot.style.boxShadow = v.selected
      ? `0 0 0 3px ${dev}, 0 1px 4px rgba(0,0,0,.45)`
      : '0 1px 4px rgba(0,0,0,.4)'
  }
  if (arrow) {
    if (typeof v.cog === 'number' && Number.isFinite(v.cog)) {
      arrow.style.display = 'block'
      arrow.style.borderBottom = `7px solid ${dev}`
      // rotate the inner layer only — never `wrap` (see createDeviceMarkerEl).
      if (rot) rot.style.transform = `rotate(${String(v.cog)}deg)`
    } else {
      arrow.style.display = 'none'
      if (rot) rot.style.transform = ''
    }
  }
  if (v.label !== undefined) wrap.title = v.label
}
