import type { Geofence } from '../api/types'

export interface MapMarker {
  sn: string
  lat: number
  lon: number
  label: string
  online: boolean
  cog?: number // heading (deg) — shows a rotating arrow on the marker
  color?: string // stable per-device identity colour (see lib/deviceColor). Falls back to a default.
}

export interface DraftShape {
  kind: 'circle' | 'polygon'
  center?: [number, number] // WGS-84 [lon,lat]
  radius_m?: number
  polygon?: [number, number][] // WGS-84
}

// MapOverlay is one independent, colour-coded accuracy layer on the map: a filled
// circle (radiusM metres) with a centre dot at its own position. Used to render the
// GPS / 基站 / WiFi sources simultaneously without them overwriting each other.
export interface MapOverlay {
  id: string // stable key, e.g. 'gps' | 'cell' | 'wifi'
  lat: number // WGS-84
  lon: number // WGS-84
  radiusM: number // accuracy radius in metres (0 = draw centre dot only)
  color: string // hex, e.g. '#f57c00'
  label?: string // tooltip on the centre dot (legend lives in the info card)
}

export interface MapViewProps {
  markers: MapMarker[]
  track?: [number, number][] // WGS-84 [lon, lat] pairs
  trackColor?: string // colour of the track polyline — set to the selected device's identity colour
  fitTrack?: boolean // auto-fit the viewport to the track (default true). Off for live trails.
  autoFit?: boolean // on first load, fit the viewport to all markers (device cluster)
  selected?: string | null
  follow?: boolean // pan to keep the selected device centered as it moves (default true)
  onSelect?: (sn: string) => void
  geofences?: Geofence[]
  draft?: DraftShape | null
  // Independent positioning-source layers (GPS / 基站 / WiFi) drawn simultaneously,
  // each with its own centre + accuracy circle. Coexists with markers/draft/track.
  overlays?: MapOverlay[]
  onMapClick?: (lonLatWgs84: [number, number]) => void
  // Reports the visible map bounds in WGS-84 [w,s,e,n] after pan/zoom, so the caller
  // can bound the realtime stream to the viewport. Debounced by the engine's moveend.
  onViewport?: (bboxWgs84: [number, number, number, number]) => void
}
