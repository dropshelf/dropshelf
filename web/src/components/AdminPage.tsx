import { useRef, useState, type ReactNode, type RefObject } from 'react'
import { createPortal } from 'react-dom'
import { NavLink } from 'react-router'
import { detailOf } from '../api/client'
import { useInstance, useMe } from '../api/queries'
import type { User } from '../api/types'
import NotFound from './NotFound'
import { tabClass } from './ui/Tabs'

const tabs = [
  { to: '/admin/users', label: 'Users' },
  { to: '/admin/drops', label: 'Drops' },
  { to: '/admin/settings', label: 'Settings' },
  // Connectors is listed only while the instance reports them on (design connectors.md, Anatomy).
  { to: '/admin/connectors', label: 'Connectors', connectors: true },
]

/**
 * AdminPage is the frame the admin screens share (design components/admin.md, Frame): the check that
 * the reader is an admin, one heading, Admin, kept for screen readers and not drawn, then one bar with
 * the tabs on the left and the screen's own tools on the right (dashboard.js, renderAdmin). The tabs
 * are v2's Tabs as links, each at its own address, the current one a --press chip with
 * aria-current="page". Under the bar is the tab's own heading for screen readers, which is what title
 * names.
 *
 * The check comes first and the screen's own content is rendered only after it, so a member who is
 * not an admin never sends one of the admin reads: they get the same Not found as any other address,
 * and the server's 403 is never asked for. The server refuses them either way; this is about the page
 * not announcing a panel they cannot use.
 *
 * children is a function of the reader, the heading and the tools. The heading, Admin, is where a
 * window opened from a row gives the focus back when that row has gone, so each screen needs a hold of
 * it, and it is on screen in every state the screen has. tools is the place on the bar a screen puts
 * its filters and search, with Tools.
 */
export default function AdminPage({
  title,
  children,
}: {
  title: string
  children: (me: User, heading: RefObject<HTMLHeadingElement | null>, tools: HTMLElement | null) => ReactNode
}) {
  const me = useMe()
  const instance = useInstance()
  const heading = useRef<HTMLHeadingElement>(null)
  const [tools, setTools] = useState<HTMLDivElement | null>(null)

  if (me.isPending) {
    return (
      <p role="status" className="text-label text-text-muted">
        Loading
      </p>
    )
  }
  if (me.isError) {
    return (
      <p role="alert" className="text-label text-danger">
        {detailOf(me.error)}
      </p>
    )
  }
  if (!me.data.admin) return <NotFound />

  return (
    <div>
      {/* The page's heading is not drawn: the bar above already says Admin and the tabs say where.
          It stays for screen readers, and as the place a closed window hands the focus back to. */}
      <h1 ref={heading} tabIndex={-1} className="sr-only">
        Admin
      </h1>
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2 pb-3">
        {/* NavLink marks the current tab with aria-current="page", which tabClass draws as the chip. */}
        <nav aria-label="Admin" className="flex flex-wrap gap-1">
          {tabs.filter((t) => !t.connectors || instance.data?.platform?.connectors?.enabled).map((t) => (
            <NavLink key={t.to} to={t.to} className={tabClass}>
              {t.label}
            </NavLink>
          ))}
        </nav>
        {/* The tools take the rest of the bar's line, so an opening search grows into it, not onto a new line. */}
        <div ref={setTools} className="flex grow flex-wrap items-center justify-end gap-1.5 empty:hidden max-[640px]:w-full" />
      </div>
      <h2 className="sr-only">{title}</h2>
      {children(me.data, heading, tools)}
      {instance.data?.version && (
        <footer className="mt-8 border-t border-line pt-3 text-xs text-text-muted">
          dropshelf <code className="font-mono">{instance.data.version}</code>
        </footer>
      )}
    </div>
  )
}

/**
 * Tools puts a screen's filters and search on the admin bar, at the right of the tabs. They render
 * once the bar is on the page, which is the render after the screen's first.
 */
export function Tools({ at, children }: { at: HTMLElement | null; children: ReactNode }) {
  return at ? createPortal(children, at) : null
}
