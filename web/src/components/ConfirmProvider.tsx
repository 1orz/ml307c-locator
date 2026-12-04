import { Button, Dialog, DialogActions, DialogContent, DialogContentText, DialogTitle } from '@mui/material'
import { createContext, useCallback, useContext, useState, type ReactNode } from 'react'
import { useT } from '../lib/i18n'

interface ConfirmOptions {
  title: string
  message: string
  confirmText?: string
  danger?: boolean
}

type ConfirmFn = (opts: ConfirmOptions) => Promise<boolean>

const ConfirmContext = createContext<ConfirmFn>(() => Promise.resolve(false))

export function useConfirm(): ConfirmFn {
  return useContext(ConfirmContext)
}

interface PendingState {
  opts: ConfirmOptions
  resolve: (v: boolean) => void
}

export function ConfirmProvider({ children }: { children: ReactNode }) {
  const t = useT()
  const [pending, setPending] = useState<PendingState | null>(null)

  const confirm = useCallback<ConfirmFn>(
    (opts) =>
      new Promise<boolean>((resolve) => {
        // If a confirm is already open, resolve it false before replacing it so its
        // awaiter never hangs forever.
        setPending((prev) => {
          if (prev) prev.resolve(false)
          return { opts, resolve }
        })
      }),
    [],
  )

  const settle = (value: boolean) => {
    if (pending) pending.resolve(value)
    setPending(null)
  }

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <Dialog
        open={pending !== null}
        onClose={() => {
          settle(false)
        }}
      >
        <DialogTitle>{pending?.opts.title}</DialogTitle>
        <DialogContent>
          <DialogContentText>{pending?.opts.message}</DialogContentText>
        </DialogContent>
        <DialogActions>
          <Button
            onClick={() => {
              settle(false)
            }}
          >
            {t('取消')}
          </Button>
          <Button
            variant="contained"
            color={pending?.opts.danger ? 'error' : 'primary'}
            onClick={() => {
              settle(true)
            }}
          >
            {pending?.opts.confirmText ?? t('确定')}
          </Button>
        </DialogActions>
      </Dialog>
    </ConfirmContext.Provider>
  )
}
