import { useRef } from 'react'
import { useInstance } from '../api/queries'
import Servers from '../components/connections/Servers'
import TokenLists from '../components/connections/TokenLists'

/**
 * Connections is everything that holds a member's access, on one page: the MCP servers they signed
 * in to, which drops read with that sign-in, then the apps an agent signed in from and the tokens
 * they made, which use dropshelf as them. Three lists of the same rows at the same column widths, so
 * what holds access is read in one look.
 *
 * The servers show only where the instance has connectors on, and nothing asks for them otherwise.
 * The header names the page, so the h1 is for screen readers and the focus alone, and no intro
 * line repeats the three sections (design-system.html, Lists and tables).
 */
export default function Connections() {
  const instance = useInstance()
  // On screen in every state and the name of what the reader was working on, so it is the focus
  // target when nothing better survives. tabIndex -1 makes it focusable to script without putting
  // a heading into the Tab order.
  const heading = useRef<HTMLHeadingElement>(null)
  return (
    <div className="pt-1 pb-10">
      <h1 ref={heading} tabIndex={-1} className="sr-only">
        Connections
      </h1>
      {instance.data?.platform?.connectors?.enabled === true && <Servers />}
      <TokenLists heading={heading} />
    </div>
  )
}
