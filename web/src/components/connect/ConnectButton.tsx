import { Plug, Server } from 'lucide-react'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { useConnections } from '../../api/connections'
import type { Instance } from '../../api/types'
import * as Menu from '../ui/Menu'
import { buttonClass } from '../ui/buttonClass'
import ConnectDialog from './ConnectDialog'

// On a phone only the plug shows, in a square button.
const button = `${buttonClass({ variant: 'ai' })} max-sm:w-8 max-sm:px-0`

/**
 * ConnectButton is the header's Connect agent (design-system.html, Buttons): the ai kind, an iris
 * soft fill with the plug, the same icon as the dialog's tile. Iris is kept for agents, so this is
 * the one iris button in the header. It says only Connect agent: whether an agent is signed in, and
 * when it was last used, is in the dialog, where it can be said truthfully. On a phone the words hide
 * and the plug stays, with the words still its name.
 *
 * Where an admin has added MCP servers, connecting goes two ways, so the button asks first
 * (explorations/connect-mcp-hint-explorations.html, D): a menu of Your agent, which opens the
 * dialog, and MCP servers, which opens Connections and says how many wait for the member's
 * sign-in. With no servers there is nothing to ask, and the button opens the dialog at once.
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
      <Plug aria-hidden="true" />
      <span className="max-sm:sr-only">Connect agent</span>
    </>
  )
  return (
    <>
      {servers.length === 0 ? (
        <button type="button" onClick={() => setOpen(true)} className={button}>
          {face}
        </button>
      ) : (
        <Menu.Root>
          <Menu.Trigger asChild>
            <button type="button" className={button}>
              {face}
            </button>
          </Menu.Trigger>
          <Menu.Content align="end" className="min-w-64">
            <Menu.Item className="h-auto! items-start! py-2" onSelect={() => setOpen(true)}>
              {/* The design system's icons: plug in iris for connecting an agent, server for an MCP server. */}
              <Plug aria-hidden="true" className="mt-[2.5px] text-ai!" />
              <span className="grid">
                <b className="font-medium">Your agent</b>
                <span className="text-xs text-text-muted">Claude Code, Codex and others</span>
              </span>
            </Menu.Item>
            <Menu.Item asChild className="h-auto! items-start! py-2">
              <Link to="/connections">
                <Server aria-hidden="true" className="mt-[2.5px]" />
                <span className="grid">
                  <b className="font-medium">MCP servers</b>
                  {waiting > 0 ? (
                    <span className="inline-flex items-center gap-1.5 text-xs text-warning before:size-1.5 before:rounded-full before:bg-current before:content-['']">
                      {`${waiting} ${waiting === 1 ? 'waits' : 'wait'} for your sign-in`}
                    </span>
                  ) : (
                    <span className="text-xs text-text-muted">{`${servers.length} connected`}</span>
                  )}
                </span>
              </Link>
            </Menu.Item>
          </Menu.Content>
        </Menu.Root>
      )}
      <ConnectDialog open={open} onOpenChange={setOpen} instance={instance} />
    </>
  )
}
