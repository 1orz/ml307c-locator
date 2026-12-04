import { getBasemap } from '../lib/basemaps'
import { useSettings } from '../store/settings'
import AMapView from './AMapView'
import MapLibreView from './MapLibreView'
import type { MapViewProps } from './mapTypes'

export type { DraftShape, MapMarker, MapOverlay } from './mapTypes'

// MapView dispatches to the right rendering engine for the active basemap:
// the official AMap JS API for the high-clarity 高德 basemap, MapLibre for the rest.
export default function MapView(props: MapViewProps) {
  const basemapId = useSettings((s) => s.basemapId)
  return getBasemap(basemapId).engine === 'amap' ? <AMapView {...props} /> : <MapLibreView {...props} />
}
