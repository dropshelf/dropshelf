import { useEffect, useRef, useState } from 'react'
import { detailOf } from '../api/client'
import { useBookmarks, useSites, useUserSites } from '../api/queries'
import type { Owner, Site, User } from '../api/types'
import DeleteDialog from './DeleteDialog'
import DisableUserDialog from './DisableUserDialog'
import RetentionDialog from './RetentionDialog'
import SiteRow from './SiteRow'
import Button from './ui/Button'

const th = 'whitespace-nowrap py-2 pr-3 font-medium'

/**
 * Source is which listing this is. The three are different routes rather than one route filtered:
 * mine is the caller's own sites, user is a member's sites as the caller may see them, and bookmarks
 * is the caller's own saved sites.
 *
 * bookmarks carries no id on purpose. A bookmark is private to the member who made it, and the only
 * route that answers with one reads the member off the session, so there is nothing to pass and no
 * way to spell a request for someone else's. Adding an id here would be the first half of that bug.
 */
export type Source = { kind: 'mine' } | { kind: 'user'; id: string } | { kind: 'bookmarks' }

/**
 * SitesList is spec 11's list: a row per site, a search box that filters by name through ?q=, and
 * Load more, which pages with the cursor the server gave. With all it is the admin view of everyone's
 * sites, which adds an owner column and the one destructive admin action on the screen. With source
 * it is the same table over one of the other two listings, on a member's profile.
 *
 * The three dialogs are mounted here rather than inside the row, once for the list: a dialog per row
 * would put as many copies of each on the page as there are sites, and only one can ever be open.
 * They are opened from a row and so are closed with that row sometimes gone, which is why this is
 * also the thing that names where the focus goes when it is.
 */
export default function SitesList({ all, me, source = { kind: 'mine' } }: { all: boolean; me: User; source?: Source }) {
  const [typed, setTyped] = useState('')
  const [q, setQ] = useState('')
  // Debounced, so a name typed one letter at a time is one query and not one per keystroke. The
  // typed value is what the field shows, and q is what the server is asked about.
  useEffect(() => {
    const t = setTimeout(() => setQ(typed.trim()), 250)
    return () => clearTimeout(t)
  }, [typed])

  // All three are called, because a hook cannot be called conditionally, and only the chosen one is
  // enabled, so exactly one request goes out. The member id is blank for the two kinds that have
  // none, and that query is off, so the blank is never in a URL.
  const mine = useSites(all, q, source.kind === 'mine')
  const theirs = useUserSites(source.kind === 'user' ? source.id : '', q, source.kind === 'user')
  const marks = useBookmarks(source.kind === 'bookmarks')
  const sites = source.kind === 'user' ? theirs : source.kind === 'bookmarks' ? marks : mine
  // A bookmarks listing takes no q, so the box that would send one is not offered.
  const searchable = source.kind !== 'bookmarks'
  const [retention, setRetention] = useState<Site | null>(null)
  const [deleting, setDeleting] = useState<Site | null>(null)
  const [disabling, setDisabling] = useState<Owner | null>(null)
  const items = sites.data?.pages.flatMap((p) => p.items) ?? []
  const showOwner = all && me.admin

  // Where the focus goes when the row that opened a dialog is not there to take it back: a delete
  // removes its own row, and deleting the only site removes the table as well, so the fallback has
  // to be something that is on screen in every state this list has. The heading is, empty list
  // included, and it names the region the reader was working in. tabIndex -1 makes it focusable to
  // script without putting a heading into the Tab order, where it does not belong.
  const heading = useRef<HTMLHeadingElement>(null)
  // On its own screen this list is the page, so its heading is the h1. On a profile it is a section
  // under the member's name, and two of them share the page, so it steps down a level rather than
  // giving one page three h1s.
  const H = source.kind === 'mine' ? 'h1' : 'h2'

  return (
    <div className="space-y-3">
      <div className="flex items-center justify-between gap-4">
        <H ref={heading} tabIndex={-1} className="text-xl font-semibold focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-brand">
          {all ? 'All sites' : source.kind === 'bookmarks' ? 'Your bookmarks' : source.kind === 'user' ? 'Sites' : 'Your sites'}
        </H>
        {/* type="search" is the searchbox role, so the role attribute the brief carried is left off
            and the name comes from the label alone. */}
        {searchable && (
          <input
            type="search"
            aria-label="Search sites"
            placeholder="Search by name"
            value={typed}
            onChange={(e) => setTyped(e.target.value)}
            className="w-64 rounded border border-gray-300 px-2 py-1 text-sm"
          />
        )}
      </div>

      {sites.isPending && (
        <p role="status" className="text-sm text-muted">
          Loading sites
        </p>
      )}
      {/* The read has retries off, so the reason is on screen at once and asking again is the
          reader's own move rather than something they wait behind. */}
      {sites.isError && (
        <div className="space-y-2 rounded-xl border border-red-200 bg-red-50 p-4">
          <p role="alert" className="text-sm text-red">
            The sites could not be loaded. {detailOf(sites.error)}
          </p>
          <Button variant="secondary" onClick={() => void sites.refetch()}>
            Try again
          </Button>
        </div>
      )}
      {sites.isSuccess && items.length === 0 && (
        <p className="rounded-xl border border-dashed border-gray-300 p-6 text-sm text-muted">
          {q
            ? 'No sites match that name.'
            : source.kind === 'bookmarks'
              ? 'You have not bookmarked anything yet.'
              : source.kind === 'user'
                ? // What the reader may see, not what the member has: the server filtered this
                  // listing by who asked, so a member with private sites reads as empty here and
                  // the sentence says which of the two it is.
                  'This member has no sites you can see.'
                : 'No sites yet. A drop site is a folder of static files served at its own address for as long as you keep it. Drop one above to start.'}
        </p>
      )}

      {items.length > 0 && (
        <div className="overflow-x-auto rounded-xl border border-gray-200 bg-white">
          <table className="w-full min-w-3xl text-left">
            <thead className="text-xs uppercase text-muted">
              <tr>
                <th scope="col" className="px-3 py-2 font-medium">Site</th>
                {showOwner && <th scope="col" className={th}>Owner</th>}
                <th scope="col" className={th}>Size</th>
                <th scope="col" className={th}>Files</th>
                <th scope="col" className={th}>Expiry</th>
                <th scope="col" className={th}>Last deploy</th>
                <th scope="col" className={th}>Reactions</th>
                <th scope="col" className={th}>
                  <span className="sr-only">Actions</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {items.map((s) => (
                <SiteRow key={s.slug} site={s} me={me} showOwner={showOwner} onRetention={setRetention} onDelete={setDeleting} onDisableOwner={setDisabling} />
              ))}
            </tbody>
          </table>
        </div>
      )}

      {sites.hasNextPage && (
        <Button variant="secondary" onClick={() => void sites.fetchNextPage()} disabled={sites.isFetchingNextPage}>
          Load more
        </Button>
      )}

      <RetentionDialog site={retention} onClose={() => setRetention(null)} fallbackFocus={heading} />
      <DeleteDialog site={deleting} onClose={() => setDeleting(null)} fallbackFocus={heading} />
      <DisableUserDialog owner={disabling} onClose={() => setDisabling(null)} fallbackFocus={heading} />
    </div>
  )
}
