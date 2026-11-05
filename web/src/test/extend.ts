import { Shapes } from 'lucide-react'
import type { GrantRef } from '../api/types'
import { registerGrantKind, registerNotification, registerPolicy } from '../lib/extend'

/*
 * One more grant kind, policy and notification kind than the dashboard's own, registered for the
 * tests that cover the paths a registered one takes: crew (a grant naming a crew, typed by name),
 * held (a policy that holds every new query for an admin) and query_held (the line it gives the
 * admins). A test file that needs them imports this.
 */
registerGrantKind({
  kind: 'crew',
  icon: Shapes,
  lines: (v) => ({ name: v, line2: 'Crew' }),
  short: (v) => `${v} (crew)`,
  phrase: (v) => `the crew ${v}`,
  // The crews the connector test server's members are in.
  useOptions: () => ['data-analytics', 'sales-ops'].map((c) => ({ ref: { kind: 'crew', value: c } as GrantRef, name: c, line2: 'Crew' })),
  typed: (text) => {
    const t = text.trim()
    return t && !t.includes('@') ? { ref: { kind: 'crew', value: t } as GrantRef, name: `Use crew "${t}"`, line2: 'Crew' } : null
  },
})
registerPolicy({ value: 'held', title: 'Held', help: 'A new or changed query waits for an admin to approve it.', holds: true })
registerNotification('query_held', {
  icon: Shapes,
  sentence: (n) => ({ who: '', rest: n.count > 1 ? `${n.count} queries on` : 'A query on', drop: n.drop.name ?? n.drop.slug, after: n.count > 1 ? 'are held for an admin' : 'is held for an admin' }),
  href: (n) => `/admin/connectors/queries?${new URLSearchParams({ drop: n.drop.slug, ...(n.query?.source ? { source: n.query.source } : {}), state: 'pending' })}`,
  secondLine: (n) => (n.query ? { text: `${n.query.name} · source ${n.query.source}`, mono: true } : null),
})
