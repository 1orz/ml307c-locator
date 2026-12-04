import { create } from 'zustand'

// BBox is a WGS-84 viewport [west, south, east, north].
export type BBox = [number, number, number, number]

// useLiveControl holds the desired realtime subscription filter. The map pushes the
// current viewport here; useRealtime forwards it to the server so position fixes are
// bounded to what's on screen (alerts are always delivered regardless).
interface LiveControl {
  bbox: BBox | null
  setBbox: (b: BBox | null) => void
}

export const useLiveControl = create<LiveControl>((set) => ({
  bbox: null,
  setBbox: (bbox) => { set({ bbox }) },
}))
