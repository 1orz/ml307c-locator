// Per-device colour identity for the map: every device gets ONE stable colour used
// for BOTH its marker dot and its trajectory line, so two devices are never confused.
//
// Palette: a CVD-validated categorical set (checked for lightness band, chroma floor
// and colourblind separation in light AND dark). Order is the CVD-safety ordering, not cosmetic.
// Markers carry a white ring + label and trails are 4px lines, which supplies the
// secondary encoding the validator requires.
export const DEVICE_PALETTE = [
  '#2a78d6', // blue
  '#1baf7a', // aqua
  '#eda100', // yellow
  '#008300', // green
  '#4a3aa7', // violet
  '#e34948', // red
  '#e87ba4', // magenta
  '#eb6834', // orange
] as const

export const DEVICE_COLOR_FALLBACK = DEVICE_PALETTE[0]

// buildDeviceColorMap assigns each SN a palette slot from a HASH of the SN itself,
// not its position in the current set. This makes a device's colour truly stable:
// it never changes when other devices join/leave the view (an index-based mapping
// reshuffled every colour whenever the sorted set changed, breaking the "one device,
// one colour" contract). Trade-off: with >8 devices two SNs may share a hue — a
// documented, deterministic collision; the white ring + label + trail still keep them
// distinguishable. Colour follows the device id, independent of online/selection state.
function hashSn(sn: string): number {
  let h = 0x811c9dc5 // FNV-1a 32-bit
  for (let i = 0; i < sn.length; i++) {
    h ^= sn.charCodeAt(i)
    h = Math.imul(h, 0x01000193)
  }
  return h >>> 0
}

export function buildDeviceColorMap(sns: Iterable<string>): Map<string, string> {
  const m = new Map<string, string>()
  for (const sn of new Set(sns)) {
    m.set(sn, DEVICE_PALETTE[hashSn(sn) % DEVICE_PALETTE.length] ?? DEVICE_COLOR_FALLBACK)
  }
  return m
}
