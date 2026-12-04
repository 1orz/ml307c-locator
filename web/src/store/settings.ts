import { create } from 'zustand'
import { persist } from 'zustand/middleware'

export type ThemeMode = 'light' | 'dark' | 'system'
export type Lang = 'zh' | 'en'

interface SettingsState {
  basemapId: string
  tiandituKey: string
  themeMode: ThemeMode
  lang: Lang
  // Custom platform name override. Empty = fall back to the built-in bilingual name
  // (i18n app.title). When set, it drives the top-bar title, the document.title, and
  // the login page. Resolved via usePlatformName() in lib/i18n.
  platformName: string
  setBasemap: (id: string) => void
  setTiandituKey: (k: string) => void
  setThemeMode: (m: ThemeMode) => void
  setLang: (l: Lang) => void
  setPlatformName: (n: string) => void
}

export const useSettings = create<SettingsState>()(
  persist(
    (set) => ({
      basemapId: 'osm',
      tiandituKey: '',
      themeMode: 'system',
      lang: 'zh',
      platformName: '',
      setBasemap: (id) => {
        set({ basemapId: id })
      },
      setTiandituKey: (k) => {
        set({ tiandituKey: k })
      },
      setThemeMode: (m) => {
        set({ themeMode: m })
      },
      setLang: (l) => {
        set({ lang: l })
      },
      setPlatformName: (n) => {
        set({ platformName: n })
      },
    }),
    { name: 'locator-settings' },
  ),
)
