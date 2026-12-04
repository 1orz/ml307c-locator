// Positioning-source palette shared across the map overlays and info panels, so the
// on-map colour of a source (GPS / 基站 / WiFi) always matches its legend/label.
// GPS is the primary marker; 基站/WiFi are independent overlay circles.
const SRC_COLOR: Record<string, string> = { gps: '#3b5bdb', cell: '#f57c00', wifi: '#8e24aa' }
const SRC_LABEL: Record<string, string> = { gps: 'GPS', cell: '基站', wifi: 'WiFi' }

export function srcColor(src: string): string {
  return SRC_COLOR[src] ?? '#666'
}

export function srcLabel(src: string): string {
  return SRC_LABEL[src] ?? src
}

// gpsRingRadius maps HDOP to an on-map accuracy radius (m); smaller = more precise.
export function gpsRingRadius(hdop: number | null | undefined): number {
  return hdop != null && hdop > 0 ? Math.max(8, Math.round(hdop * 5)) : 15
}
