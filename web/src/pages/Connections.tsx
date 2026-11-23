import { useRef } from 'react'
import { useLocation, useNavigate } from 'react-router'
import { useConnections } from '../api/connections'
import { useInstance } from '../api/queries'
import Sources from '../components/connections/Sources'
import TokenLists from '../components/connections/TokenLists'
import * as Tabs from '../components/ui/Tabs'

type View = 'sources' | 'tokens'
const paths: Record<View, string> = { sources: '/connections', tokens: '/connections/tokens' }

/**
 * Connections answers two questions, one tab each (design-system.html, Lists and tables). Data
 * sources, the default, is every source the member may use in a drop and the sign-ins the MCP
 * servers among them ask for. Apps and tokens is what acts as the member: the apps an agent signed
 * in from and the tokens they made. Links that send someone to connect (?connect=) land on the
 * default tab at /connections; /connections/tokens is the second.
 *
 * Where the instance has connectors off there are no sources, so the page is the apps and tokens
 * alone, with no tabs. The header names the page, so the h1 is for screen readers and the focus.
 */
export default function Connections() {
  const instance = useInstance()
  const { pathname } = useLocation()
  const navigate = useNavigate()
  const on = instance.data?.platform?.connectors?.enabled === true
  const connections = useConnections(on)
  const needs = connections.data?.filter((c) => c.state === 'needs_reauth').length ?? 0
  // On screen in every state and the name of what the reader was working on, so it is the focus
  // target when nothing better survives. tabIndex -1 makes it focusable to script without putting
  // a heading into the Tab order.
  const heading = useRef<HTMLHeadingElement>(null)
  const view: View = pathname.startsWith(paths.tokens) ? 'tokens' : 'sources'
  return (
    <div className="pt-1 pb-10">
      <h1 ref={heading} tabIndex={-1} className="sr-only">
        Connections
      </h1>
      {/* Until the instance answers, the tokens address can show its lists; the sources wait for it. */}
      {instance.isPending ? (
        view === 'tokens' && <TokenLists heading={heading} />
      ) : on ? (
        <Tabs.Root value={view} onValueChange={(v) => navigate({ pathname: paths[v as View] }, { replace: true })}>
          <Tabs.List aria-label="Connections">
            <Tabs.Trigger value="sources" aria-label={needs ? `Data sources, ${needs} needs you` : undefined}>
              Data sources
              {/* Words with the number, so colour never carries the meaning alone (design-system.html, rule-status-words). */}
              {needs > 0 && (
                <span aria-hidden="true" className="text-xs font-medium text-warning">
                  <span className="font-mono">{needs}</span> needs you
                </span>
              )}
            </Tabs.Trigger>
            <Tabs.Trigger value="tokens">Apps and tokens</Tabs.Trigger>
          </Tabs.List>
          <Tabs.Content value={view} className="pt-4 outline-none">
            {view === 'sources' ? <Sources /> : <TokenLists heading={heading} />}
          </Tabs.Content>
        </Tabs.Root>
      ) : (
        <TokenLists heading={heading} />
      )}
    </div>
  )
}
