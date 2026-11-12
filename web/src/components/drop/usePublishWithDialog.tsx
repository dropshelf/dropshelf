import { useState, type ReactNode } from 'react'
import { liveMovedOf, type LiveMoved } from '../../api/client'
import { usePublishVersion } from '../../api/queries'
import LiveMovedDialog from './LiveMovedDialog'

type Options = { onSuccess?: () => void; onError?: (e: Error) => void }

/**
 * usePublishWithDialog publishes a version and, when the server refuses because something was
 * published after it was started, shows who and what in a dialog that offers to open the live version
 * or publish anyway (design 2026-11-11 section 6.9). Every place that offers Publish uses this one.
 * openLive is where Open goes: the drop's own address serves the live version.
 */
export function usePublishWithDialog(slug: string, openLive: () => void): {
  publish: (id: string, opts?: Options) => void
  isPending: boolean
  error: Error | null
  dialog: ReactNode
} {
  const mutation = usePublishVersion(slug)
  const [refused, setRefused] = useState<{ id: string; refusal: LiveMoved; opts?: Options } | null>(null)
  const publish = (id: string, opts?: Options) =>
    mutation.mutate(
      { id },
      {
        onSuccess: () => opts?.onSuccess?.(),
        onError: (e) => {
          const refusal = liveMovedOf(e)
          if (refusal) setRefused({ id, refusal, opts })
          else opts?.onError?.(e)
        },
      },
    )
  const dialog = refused ? (
    <LiveMovedDialog
      refusal={refused.refusal}
      publishing={mutation.isPending}
      onCancel={() => {
        setRefused(null)
        mutation.reset()
      }}
      onOpenLive={() => {
        setRefused(null)
        mutation.reset()
        openLive()
      }}
      onPublishAnyway={() =>
        mutation.mutate(
          { id: refused.id, force: true },
          {
            onSuccess: () => {
              setRefused(null)
              refused.opts?.onSuccess?.()
            },
            onError: (e) => {
              setRefused(null)
              refused.opts?.onError?.(e)
            },
          },
        )
      }
    />
  ) : null
  return { publish, isPending: mutation.isPending, error: refused ? null : mutation.error, dialog }
}
