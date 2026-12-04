import { create } from 'zustand'
import { persist } from 'zustand/middleware'
import type { AuthResp, User } from '../api/types'

interface AuthState {
  accessToken: string | null
  refreshToken: string | null
  user: User | null
  setSession: (r: AuthResp) => void
  setUser: (u: User) => void
  clear: () => void
}

export const useAuth = create<AuthState>()(
  persist(
    (set) => ({
      accessToken: null,
      refreshToken: null,
      user: null,
      setSession: (r) => {
        set({ accessToken: r.access_token, refreshToken: r.refresh_token, user: r.user })
      },
      setUser: (u) => {
        set({ user: u })
      },
      clear: () => {
        set({ accessToken: null, refreshToken: null, user: null })
      },
    }),
    { name: 'locator-auth' },
  ),
)
