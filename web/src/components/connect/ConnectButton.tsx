import { Plug } from 'lucide-react'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import type { Instance } from '../../api/types'
import ConnectDialog from './ConnectDialog'

/**
 * ConnectButton is the AI ring (design-system.md, "AI ring"): the one place the interface signals
 * AI, a pill around the button that connects a person's agent. The ring is the system's conic
 * gradient blended in oklab, mirrored so it has no seam, one turn every 6 seconds and still under
 * reduced motion. It says only Connect: whether an agent is signed in, and when it was last used,
 * is in the dialog, where it can be said truthfully (design 1.31.0).
 */
export default function ConnectButton({ instance, open: openProp, onOpenChange }: { instance: Instance; open?: boolean; onOpenChange?: (o: boolean) => void }) {
  const [own, setOwn] = useState(false)
  const navigate = useNavigate()
  const open = openProp ?? own
  const setOpen = (o: boolean) => {
    if (onOpenChange) onOpenChange(o)
    else setOwn(o)
    // /connect opens this dialog, and closing it leaves that address behind.
    if (!o && openProp !== undefined) void navigate('/')
  }
  return (
    <>
      <span className="ai-ring inline-flex rounded-full p-0.5">
        <button
          type="button"
          onClick={() => setOpen(true)}
          className="inline-flex h-8 items-center gap-2 rounded-full bg-card px-3 text-sm font-semibold text-foreground hover:bg-accent-soft focus-ring"
        >
          <Plug aria-hidden="true" className="size-4 text-brand" />
          Connect
        </button>
      </span>
      <ConnectDialog open={open} onOpenChange={setOpen} instance={instance} />
    </>
  )
}
