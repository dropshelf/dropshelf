import { useRef, type ReactNode, type RefObject } from 'react'
import { NavLink } from 'react-router'
import { detailOf } from '../api/client'
import { useInstance, useMe } from '../api/queries'
import type { User } from '../api/types'
import NotFound from './NotFound'

const tabs = [
  { to: '/admin/users', label: 'Users' },
  { to: '/admin/drops', label: 'Drops' },
  { to: '/admin/settings', label: 'Settings' },
  // Connectors is listed only while the instance reports them on (design connectors.md, Anatomy).
  { to: '/admin/connectors', label: 'Connectors', connectors: true },
]

/**
 * AdminPage is the frame the three admin screens share: the check that the reader is an admin, the
 * heading, and the links between the three.
 *
 * The check comes first and the screen's own content is rendered only after it, so a member who is
 * not an admin never sends one of the admin reads: they get the same Not found as any other address,
 * and the server's 403 is never asked for. The server refuses them either way; this is about the page
 * not announcing a panel they cannot use.
 *
 * children is a function of the reader and the heading. The heading is where a dialog opened from a
 * row gives the focus back when that row has gone, so each screen needs a hold of it, and it is on
 * screen in every state the screen has.
 */
export default function AdminPage({ title, children }: { title: string; children: (me: User, heading: RefObject<HTMLHeadingElement | null>) => ReactNode }) {
  const me = useMe()
  const instance = useInstance()
  const heading = useRef<HTMLHeadingElement>(null)

  if (me.isPending) {
    return (
      <p role="status" className="text-sm text-muted-foreground">
        Loading
      </p>
    )
  }
  if (me.isError) {
    return (
      <p role="alert" className="text-sm text-danger">
        {detailOf(me.error)}
      </p>
    )
  }
  if (!me.data.admin) return <NotFound />

  return (
    <div className="space-y-4">
      <nav aria-label="Admin" className="flex gap-4 border-b text-sm">
        {tabs.filter((t) => !t.connectors || instance.data?.platform?.connectors?.enabled).map((t) => (
          <NavLink
            key={t.to}
            to={t.to}
            className={({ isActive }) => `-mb-px border-b-2 px-1 py-2 ${isActive ? 'border-brand font-medium text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground'}`}
          >
            {t.label}
          </NavLink>
        ))}
      </nav>
      <h1 ref={heading} tabIndex={-1} className="text-xl font-semibold focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand">
        {title}
      </h1>
      {children(me.data, heading)}
    </div>
  )
}
