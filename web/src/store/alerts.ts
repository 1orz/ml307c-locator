import { create } from 'zustand'

interface AlertsState {
  unread: number
  toast: string | null
  setUnread: (n: number) => void
  bump: (msg: string) => void
  clearUnread: () => void
  clearToast: () => void
}

// Tracks unread alert count (badge) + the latest alert message (transient snackbar).
export const useAlerts = create<AlertsState>((set) => ({
  unread: 0,
  toast: null,
  setUnread: (n) => {
    set({ unread: n })
  },
  bump: (msg) => {
    set((s) => ({ unread: s.unread + 1, toast: msg }))
  },
  clearUnread: () => {
    set({ unread: 0 })
  },
  clearToast: () => {
    set({ toast: null })
  },
}))
