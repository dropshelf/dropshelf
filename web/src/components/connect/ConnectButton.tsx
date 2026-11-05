import { Plug } from 'lucide-react'
import { useState } from 'react'
import { useNavigate } from 'react-router'
import { useTokens } from '../../api/queries'
import type { Instance } from '../../api/types'
import { cn } from '../ui/cn'
import ConnectDialog from './ConnectDialog'

/**
 * ConnectButton is the AI ring (design-system.md, "AI ring"): the one place the interface signals
 * AI, a pill around the button that connects a person's agent over MCP. The ring is the system's
 * conic gradient blended in oklab, mirrored so it has no seam, one turn every 6 seconds and still
 * under reduced motion. The dot is the control border's grey (`--input`) with no agent and success
 * with one or more, and the accessible name says how many, so color is never the only signal. An agent is a sign-in from an
 * MCP client, which the Tokens listing marks with `oauth`.
 */
export default function ConnectButton({ instance, open: openProp, onOpenChange }: { instance: Instance; open?: boolean; onOpenChange?: (o: boolean) => void }) {
  const tokens = useTokens()
  const [own, setOwn] = useState(false)
  const navigate = useNavigate()
  const open = openProp ?? own
  const setOpen = (o: boolean) => {
    if (onOpenChange) onOpenChange(o)
    else setOwn(o)
    // /connect opens this dialog, and closing it leaves that address behind.
    if (!o && openProp !== undefined) void navigate('/')
  }
  const agents = tokens.data?.items.filter((t) => t.oauth).length ?? 0
  const word = agents === 0 ? 'no agents connected' : agents === 1 ? '1 agent connected' : `${agents} agents connected`
  let path = '/mcp'
  try {
    path = new URL(instance.mcp.url).pathname
  } catch {
    // The instance's URL is the server's; an unparsable one is shown as /mcp, which it always is.
  }
  return (
    <>
      <span className="ai-ring inline-flex rounded-full p-0.5">
        <button
          type="button"
          aria-label={`Connect, ${word}`}
          onClick={() => setOpen(true)}
          className="inline-flex h-8 items-center gap-2 rounded-full bg-card pr-1.5 pl-3 text-sm font-semibold text-foreground hover:bg-accent-soft focus-ring"
        >
          <Plug aria-hidden="true" className="size-4 text-brand" />
          Connect
          <span className="hidden items-center gap-1.5 rounded-full border bg-subtle px-2 py-0.5 font-mono text-micro font-medium text-muted-foreground sm:inline-flex">
            <span aria-hidden="true" className={cn('size-1.5 rounded-full', agents > 0 ? 'bg-success' : 'bg-input')} />
            {path}
          </span>
        </button>
      </span>
      <ConnectDialog open={open} onOpenChange={setOpen} instance={instance} />
    </>
  )
}
