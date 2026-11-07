import { useId, useState, type RefObject } from 'react'
import { Link } from 'react-router'
import { detailOf } from '../api/client'
import { useAdminDrops, useAdminUsers, useTransferDrop } from '../api/queries'
import type { AdminDropFilters, Drop } from '../api/types'
import AdminPage from '../components/AdminPage'
import DeleteDialog from '../components/DeleteDialog'
import ExpiryMark from '../components/ExpiryMark'
import RetentionDialog from '../components/RetentionDialog'
import TransferDialog from '../components/TransferDialog'
import { Slot } from '../components/Slot'
import Button from '../components/ui/Button'
import { useDebounced } from '../hooks/useDebounced'
import { expiryOf } from '../lib/expiry'
import { formatBytes } from '../lib/format'

const cell = 'whitespace-nowrap py-2 pr-3 text-sm'
const th = 'whitespace-nowrap py-2 pr-3 font-medium'
const control = 'mt-1 rounded-sm border border-input bg-card px-2 py-1 text-sm'

// The values are the route's, which reads them in the configuration's vocabulary: a duration with a
// d suffix and a size in binary units. The labels say the same thing in words.
const expiring = [
  { value: '', label: 'Any expiry' },
  { value: '7d', label: 'Expiring within 7 days' },
  { value: '30d', label: 'Expiring within 30 days' },
]
const larger = [
  { value: '', label: 'Any size' },
  { value: '10MB', label: 'Larger than 10MB' },
  { value: '100MB', label: 'Larger than 100MB' },
  { value: '1GB', label: 'Larger than 1GB' },
]

/** AdminDrops is the admin panel's drops screen. */
export default function AdminDrops() {
  return <AdminPage title="Drops">{(_me, heading) => <Drops heading={heading} />}</AdminPage>
}

/**
 * Drops is every live drop with the panel's filters and the three things an admin does to someone
 * else's drop: give it to another member, change how long it is kept, and delete it. Retention and
 * delete are the drops list's own dialogs, over the same routes, which answer an admin as they answer
 * an owner.
 *
 * The owner filter is typed as an address and sent as an id, which is what the route filters by. The
 * address is looked up in the users listing, and that listing is only read once an owner is typed.
 * An address that matches nobody sends no request: listing everyone's drops in its place would answer
 * a question the reader did not ask.
 */
function Drops({ heading }: { heading: RefObject<HTMLHeadingElement | null> }) {
  const [expiry, setExpiry] = useState('')
  const [size, setSize] = useState('')
  const [ownerTyped, setOwnerTyped] = useState('')
  const [searchTyped, setSearchTyped] = useState('')
  const ownerEmail = useDebounced(ownerTyped.trim().toLowerCase(), 250)
  const q = useDebounced(searchTyped.trim(), 250)
  const users = useAdminUsers(ownerEmail !== '')
  const [transferring, setTransferring] = useState<Drop | null>(null)
  const [retention, setRetention] = useState<Drop | null>(null)
  const [deleting, setDeleting] = useState<Drop | null>(null)
  const expiryId = useId()
  const sizeId = useId()
  const ownerId = useId()

  // undefined is no owner filter, a string the id to send, and null an address with no id yet: one
  // that names nobody, or one still being looked up.
  let owner: string | null | undefined
  if (ownerEmail !== '') owner = users.data ? (users.data.items.find((u) => u.email.toLowerCase() === ownerEmail)?.id ?? null) : null
  const ownerKnown = ownerEmail === '' || typeof owner === 'string'

  // Built with only the filters that are set, in a fixed order, so that one set of filters is one
  // cache entry and one address, whichever order they were chosen in.
  const filters: AdminDropFilters = {}
  if (expiry) filters.expiring = expiry
  if (size) filters.larger = size
  if (typeof owner === 'string') filters.owner = owner
  if (q) filters.q = q
  const drops = useAdminDrops(filters, ownerKnown)
  const items = ownerKnown ? (drops.data?.pages.flatMap((p) => p.items) ?? []) : []

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-end gap-3 rounded-card border bg-card p-4">
        <div className="text-sm">
          <label htmlFor={expiryId} className="block font-medium">
            Expiring
          </label>
          <select id={expiryId} value={expiry} onChange={(e) => setExpiry(e.target.value)} className={control}>
            {expiring.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
        </div>
        <div className="text-sm">
          <label htmlFor={sizeId} className="block font-medium">
            Size
          </label>
          <select id={sizeId} value={size} onChange={(e) => setSize(e.target.value)} className={control}>
            {larger.map((o) => (
              <option key={o.value} value={o.value}>
                {o.label}
              </option>
            ))}
          </select>
        </div>
        <div className="text-sm">
          <label htmlFor={ownerId} className="block font-medium">
            Owner
          </label>
          <input id={ownerId} type="email" value={ownerTyped} onChange={(e) => setOwnerTyped(e.target.value)} placeholder="colleague@example.com" className={`${control} w-56`} />
        </div>
        <input
          type="search"
          aria-label="Search drops"
          placeholder="Search by name"
          value={searchTyped}
          onChange={(e) => setSearchTyped(e.target.value)}
          className="w-56 rounded-sm border border-input bg-card px-2 py-1 text-sm"
        />
      </div>

      {ownerEmail !== '' && users.isError && (
        <p role="alert" className="text-sm text-danger">
          The members could not be read to find that owner. {detailOf(users.error)}
        </p>
      )}
      {ownerEmail !== '' && users.isSuccess && owner === null && <p className="text-sm text-muted-foreground">No member has that address.</p>}

      {ownerKnown && drops.isLoading && (
        <p role="status" className="text-sm text-muted-foreground">
          Loading drops
        </p>
      )}
      {ownerKnown && drops.isError && (
        <div className="space-y-2 rounded-card border border-danger-line bg-danger-soft p-4">
          <p role="alert" className="text-sm text-danger">
            The drops could not be loaded. {detailOf(drops.error)}
          </p>
          <Button variant="outline" onClick={() => void drops.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {ownerKnown && drops.isSuccess && items.length === 0 && (
        <p className="rounded-card border border-dashed border-input p-6 text-sm text-muted-foreground">No drops match these filters.</p>
      )}

      {items.length > 0 && (
        <div className="overflow-x-auto rounded-card border bg-card">
          <table className="w-full min-w-3xl text-left">
            <thead className="text-xs uppercase text-muted-foreground">
              <tr>
                <th scope="col" className="px-3 py-2 font-medium">Drop</th>
                <th scope="col" className={th}>Owner</th>
                <th scope="col" className={th}>Visibility</th>
                <th scope="col" className={th}>Retention</th>
                <th scope="col" className={th}>Expiry</th>
                <th scope="col" className={th}>Live bytes</th>
                <th scope="col" className={th}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {items.map((s) => (
                <tr key={s.slug} className="border-t">
                  <td className="px-3 py-2">
                    <a href={s.url} target="_blank" rel="noopener noreferrer" className="font-mono text-sm text-brand hover:underline">
                      {s.slug}
                    </a>
                    <Link to={`/drops/${encodeURIComponent(s.slug)}`} aria-label={`Details of ${s.slug}`} className="ml-2 text-xs text-brand underline">
                      Details
                    </Link>
                  </td>
                  <td className="py-2 pr-3 text-sm">
                    <Link to={`/users/${encodeURIComponent(s.owner.id)}`} className="text-brand underline">
                      {s.owner.email}
                    </Link>
                  </td>
                  <td className={cell}>{s.visibility}</td>
                  <td className={cell}>{s.retention}</td>
                  <td className={cell}>
                    <ExpiryMark expiry={expiryOf(s)} />
                  </td>
                  <td className={`${cell} text-muted-foreground`}>{s.currentDeploy ? formatBytes(s.currentDeploy.totalBytes) : ''}</td>
                  <td className="whitespace-nowrap py-2 pr-3 text-right">
                    <div className="flex justify-end gap-1">
                      <Slot name="admin.drop.actions" slug={s.slug} fallbackFocus={heading} />
                      <Button variant="outline" aria-label={`Transfer ${s.slug}`} onClick={() => setTransferring(s)}>
                        Transfer
                      </Button>
                      <Button variant="outline" aria-label={`Retention for ${s.slug}`} onClick={() => setRetention(s)}>
                        Retention
                      </Button>
                      <Button variant="outline" aria-label={`Delete ${s.slug}`} onClick={() => setDeleting(s)}>
                        Delete
                      </Button>
                    </div>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}

      {ownerKnown && drops.hasNextPage && (
        <Button variant="outline" onClick={() => void drops.fetchNextPage()} disabled={drops.isFetchingNextPage}>
          Load more
        </Button>
      )}

      <TransferDropDialog drop={transferring} onClose={() => setTransferring(null)} fallbackFocus={heading} />
      <RetentionDialog drop={retention} onClose={() => setRetention(null)} fallbackFocus={heading} />
      <DeleteDialog drop={deleting} onClose={() => setDeleting(null)} fallbackFocus={heading} />
    </div>
  )
}

/**
 * TransferDropDialog gives one drop to the member with an address. The route takes the address
 * itself and answers 404 for one nobody has, so there is no lookup here: the server's sentence is the
 * answer.
 */
function TransferDropDialog({ drop, onClose, fallbackFocus }: { drop: Drop | null; onClose: () => void; fallbackFocus?: RefObject<HTMLElement | null> }) {
  const transfer = useTransferDrop()

  function close() {
    transfer.reset()
    onClose()
  }

  return (
    <TransferDialog
      open={drop?.slug ?? null}
      title={`Transfer ${drop?.slug ?? ''}`}
      description={`${drop?.slug ?? ''} goes to the new owner as it is, address, versions and all, whatever their own quota. ${drop?.owner.email ?? ''} can no longer change it.`}
      pending={transfer.isPending}
      error={transfer.isError ? detailOf(transfer.error) : ''}
      onSubmit={(email) => drop && transfer.mutate({ slug: drop.slug, email }, { onSuccess: () => close() })}
      onClose={close}
      fallbackFocus={fallbackFocus}
      exclude={drop ? [drop.owner.email] : []}
    />
  )
}
