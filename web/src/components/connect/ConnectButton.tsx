import { Bot, DatabaseZap, Plug } from 'lucide-react'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { useConnections } from '../../api/connections'
import type { Instance } from '../../api/types'
import * as Menu from '../ui/Menu'
import ConnectDialog from './ConnectDialog'

const pill = 'inline-flex h-8 items-center gap-2 rounded-full bg-card px-3 text-sm font-semibold text-foreground hover:bg-accent-soft focus-ring'

/**
 * ConnectButton is the AI ring (design-system.md, "AI ring"): the one place the interface signals
 * AI, a pill around the button that connects a person's agent. The ring is the system's conic
 * gradient blended in oklab, mirrored so it has no seam, one turn every 6 seconds and still under
 * reduced motion. It says only Connect: whether an agent is signed in, and when it was last used,
 * is in the dialog, where it can be said truthfully (design 1.31.0).
 *
 * Where an admin has added MCP servers, connecting goes two ways, so the button asks first
 * (explorations/connect-mcp-hint-explorations.html, D): a menu of Your agent, which opens the
 * dialog, and MCP servers, which opens Connections and says how many wait for the member's
 * sign-in. While one waits the button carries a mark. With no servers there is nothing to ask,
 * and the button opens the dialog at once.
 */
export default function ConnectButton({ instance, open: openProp, onOpenChange }: { instance: Instance; open?: boolean; onOpenChange?: (o: boolean) => void }) {
  const [own, setOwn] = useState(false)
  const navigate = useNavigate()
  const servers = useConnections(instance.platform?.connectors?.enabled === true).data ?? []
  const waiting = servers.filter((c) => c.state !== 'connected').length
  const open = openProp ?? own
  const setOpen = (o: boolean) => {
    if (onOpenChange) onOpenChange(o)
    else setOwn(o)
    // /connect opens this dialog, and closing it leaves that address behind.
    if (!o && openProp !== undefined) void navigate('/')
  }
  const face = (
    <>
      <Plug aria-hidden="true" className="size-4 text-brand" />
      Connect
    </>
  )
  return (
    <>
      <span className="ai-ring inline-flex rounded-full p-0.5">
        {servers.length === 0 ? (
          <button type="button" onClick={() => setOpen(true)} className={pill}>
            {face}
          </button>
        ) : (
          <Menu.Root>
            <Menu.Trigger asChild>
              <button type="button" className={pill}>
                {face}
              </button>
            </Menu.Trigger>
            <Menu.Content align="end" className="min-w-64">
              <Menu.Item className="items-start" onSelect={() => setOpen(true)}>
                <Bot aria-hidden="true" className="mt-0.5 size-4" />
                <span className="grid">
                  <b className="font-semibold">Your agent</b>
                  <span className="text-xs text-muted-foreground">Claude Code, Codex and others</span>
                </span>
              </Menu.Item>
              <Menu.Item asChild className="items-start">
                <Link to="/connections">
                  <DatabaseZap aria-hidden="true" className="mt-0.5 size-4" />
                  <span className="grid">
                    <b className="font-semibold">MCP servers</b>
                    {waiting > 0 ? (
                      <span className="text-xs text-warning">
                        <span aria-hidden="true" className="mr-1">
                          ▲
                        </span>
                        {`${waiting} ${waiting === 1 ? 'waits' : 'wait'} for your sign-in`}
                      </span>
                    ) : (
                      <span className="text-xs text-muted-foreground">{`${servers.length} connected`}</span>
                    )}
                  </span>
                </Link>
              </Menu.Item>
            </Menu.Content>
          </Menu.Root>
        )}
      </span>
      <ConnectDialog open={open} onOpenChange={setOpen} instance={instance} />
    </>
  )
}
