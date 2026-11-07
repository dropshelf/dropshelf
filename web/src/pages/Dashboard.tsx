import { Bookmark, Filter, Hourglass, Search, Share2, Users } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { Link, useNavigate } from 'react-router'
import { detailOf } from '../api/client'
import { useAllBookmarks, useBulkDrops, useDrops, useHomeCount, useInstance, useMe, useOwnDrops, useSharedDrops } from '../api/queries'
import type { Drop, Instance, Me, User, Visibility } from '../api/types'
import DropGrid from '../components/drops/DropGrid'
import DropList, { type Sort } from '../components/drops/DropList'
import SelectionBar from '../components/drops/SelectionBar'
import Toolbar, { type Chip } from '../components/drops/Toolbar'
import { cardStateOf, type CardState, type OpenWhere } from '../components/drops/state'
import { PAGES, type PageKey } from '../components/shell/pages'
import Button from '../components/ui/Button'
import { cn } from '../components/ui/cn'
import Dialog from '../components/ui/Dialog'
import { useDeploy } from '../hooks/useDeploy'
import { FolderDropProvider } from '../deploy/FolderDropProvider'
import { useFolderDrop } from '../hooks/useFolderDrop'
import { useDebounced } from '../hooks/useDebounced'
import { useKey } from '../hooks/useKey'
import { useStored } from '../hooks/useStored'
import { useToast } from '../hooks/useToast'
import { hostOf } from '../lib/drops'
import { isExpiring } from '../lib/expiry'
import { formatCount } from '../lib/format'
import { daysOf } from '../lib/retention'
import { sortDrops, type SortKey } from '../lib/sort'
import { dropsShort, usageOf } from '../lib/usage'
import DropBar from '../deploy/DropBar'
import DropHero from '../deploy/DropHero'
import PendingCard from '../deploy/PendingCard'
import Viewer from '../components/viewer/Viewer'

type View = 'grid' | 'list'

/** expiring is the Expiring soon page's filter: every own drop at warning or danger, soonest first. */
function expiring(drops: Drop[], now: Date): Drop[] {
  return drops.filter((d) => isExpiring(d, now))
}

/** extendTo is the retention Extend sets: a month when the instance offers it, else its default. */
function extendTo(instance: Instance): string {
  return instance.retention.presets.includes('30d') ? '30d' : instance.retention.default
}

/**
 * EmptyBox is one page's empty state: an icon, a sentence, and one way on. Your drops has the drop
 * zone's hero instead, which the drop zone task renders.
 */
function EmptyBox({ icon, title, text, action }: { icon: ReactNode; title: string; text: string; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-card border border-dashed border-input bg-card px-6 py-12 text-center">
      <span aria-hidden="true" className="grid size-10 place-items-center rounded-full bg-accent-soft text-brand [&>svg]:size-5">
        {icon}
      </span>
      <p className="text-base font-semibold">{title}</p>
      <p className="max-w-md text-sm text-muted-foreground">{text}</p>
      {action}
    </div>
  )
}

/**
 * Targets wraps the grid or list with what makes the reader's own cards and rows targets for a new
 * version: the drag state and the bind handlers from the drop-target provider, and the V key on a
 * focused card or row of theirs, which opens the folder picker for that drop.
 */
function Targets({ me, render }: { me: User; render: (targets: { possible: boolean; over: string | null }, bind: (slug: string) => Record<string, unknown>) => ReactNode }) {
  const { dragging, over, bind } = useFolderDrop()
  const deploy = useDeploy()
  useKey('v', () => {
    const active = document.activeElement
    const host = active?.closest<HTMLElement>('[data-own-slug]')
    const slug = host?.dataset.ownSlug
    if (slug) deploy.chooseFolder(slug)
  })
  void me
  return <>{render({ possible: dragging, over }, (slug) => ({ ...bind(slug), 'data-own-slug': slug }))}</>
}

/**
 * Dashboard is the one dashboard page, by Browse item (design 2026-10-17 section 7): the title row
 * with the count, the drop zone bar on Home and Your drops, the toolbar, a note line, and the drops
 * as a grid of cards or the list, with selection on Your drops and Expiring soon. Home pages through
 * the server; the other four read their whole listing and filter and sort it here.
 */
export default function Dashboard({ page, viewerSlug }: { page: PageKey; viewerSlug?: string }) {
  const me = useMe()
  const instance = useInstance()
  if (me.isPending || instance.isPending) {
    return (
      <p role="status" className="text-muted-foreground">
        Loading
      </p>
    )
  }
  if (me.isError || instance.isError) {
    return (
      <p role="alert" className="text-danger">
        Your account could not be loaded.
      </p>
    )
  }
  return <Page page={page} me={me.data} instance={instance.data} viewerSlug={viewerSlug} />
}

function Page({ page, me, instance, viewerSlug }: { page: PageKey; me: Me; instance: Instance; viewerSlug?: string }) {
  const p = PAGES[page]
  // An admin's Home is every drop, the restricted ones nobody shared with them included.
  const subtitle = page === 'home' && me.admin ? "Every drop on this instance: yours and everyone else's, restricted ones included." : p.subtitle
  const navigate = useNavigate()
  const toast = useToast()
  const [q, setQ] = useState('')
  const [sort, setSort] = useState<Sort>({ key: page === 'expiring' ? 'expires' : 'updated', desc: false })
  const [view, setView] = useStored<View>('od.view', 'grid', { read: (r) => (r === '"grid"' ? 'grid' : r === '"list"' ? 'list' : undefined), write: (v) => JSON.stringify(v) })
  const [chip, setChip] = useState('all')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [deleting, setDeleting] = useState(false)
  const bulk = useBulkDrops()
  const deploy = useDeploy()
  // The selection belongs to the page and the view it was made in.
  const [madeIn, setMadeIn] = useState(`${page}:${view}`)
  if (madeIn !== `${page}:${view}`) {
    setMadeIn(`${page}:${view}`)
    setSelected(new Set())
  }

  // One listing per page. All five hooks are called, because a hook cannot be called conditionally,
  // and only the page's own is enabled.
  const own = useOwnDrops(page === 'yours' || page === 'expiring' || page === 'home')
  const shared = useSharedDrops(page === 'shared')
  const marks = useAllBookmarks(page === 'bookmarks')
  // Home's search is the server's: the words go out once the typing pauses, trimmed and lowercased
  // the way the browser-side filter reads them, so one search is one request and one cache entry.
  const homeQ = useDebounced(q.trim().toLowerCase(), 250)
  const home = useDrops(true, homeQ, page === 'home')
  // The heading counts Home unsearched, from the same count the sidebar reads.
  const homeCount = useHomeCount(page === 'home')
  const whole = page === 'yours' || page === 'expiring' ? own : page === 'shared' ? shared : page === 'bookmarks' ? marks : null
  const listing = whole ?? home
  const now = useMemo(() => new Date(), [])

  const base = useMemo(() => {
    if (page === 'home') return home.data?.pages.flatMap((pg) => pg.items) ?? []
    const all = whole?.data ?? []
    return page === 'expiring' ? expiring(all, now) : all
  }, [page, whole?.data, home.data, now])

  // Search and the chips are applied here on the whole listings; Home's search is the server's.
  const shown = useMemo(() => {
    let out = base
    if (q && page !== 'home') out = out.filter((d) => d.slug.includes(q.trim().toLowerCase()))
    if (page === 'yours' && chip !== 'all') out = out.filter((d) => d.visibility === chip)
    // Home is paged by the server in its order (newest update first); sorting a page here would
    // re-order what is on screen each time Load more appends, so Home is not sorted in the browser.
    return page === 'home' ? out : sortDrops(out, sort.key, me.id, now, sort.desc)
  }, [base, q, page, chip, sort, me.id, now])

  // Which card wears which badge: the one upload's state, keyed by its drop.
  const states = useMemo<Record<string, CardState>>(() => {
    const out: Record<string, CardState> = {}
    for (const d of base) {
      // This session's upload, or the server's waiting version, which every session and device sees.
      // Cards and rows show it on your own drops.
      const s = cardStateOf(d, deploy.stateOf(d.slug))
      if (s) out[d.slug] = s
    }
    return out
  }, [base, deploy])
  const selectable = page === 'yours' || page === 'expiring'
  // The drop zone is on Home and Your drops (design/components/drop-zone.md): the bar, the N key, the
  // placeholder card and the phone's Choose a zip.
  const dropZone = page === 'yours' || page === 'home'
  const chips: Chip[] | undefined =
    page === 'yours'
      ? [
          { value: 'all', label: 'All', count: base.length },
          { value: 'public', label: 'Public', count: base.filter((d) => d.visibility === 'public').length },
          { value: 'restricted', label: 'Restricted', count: base.filter((d) => d.visibility === 'restricted').length },
          { value: 'private', label: 'Private', count: base.filter((d) => d.visibility === 'private').length },
        ].filter((c) => c.value !== 'private' || (instance.visibility?.allowPrivate ?? false) || c.count > 0)
      : undefined

  useKey('Escape', () => setSelected(new Set()), { enabled: selected.size > 0 })
  useKey('n', () => deploy.chooseFolder(), { enabled: dropZone })

  function onSort(key: SortKey) {
    setSort((s) => (s.key === key ? { key, desc: !s.desc } : { key, desc: false }))
  }

  function open(slug: string, where: OpenWhere) {
    const hash = where === 'overview' ? '' : `#${where}`
    void navigate(`/drops/${encodeURIComponent(slug)}${hash}`, { state: { page } })
  }

  function onAction(slug: string, action: 'make-live' | 'extend') {
    if (action === 'make-live') open(slug, 'versions')
    else bulk.extend.mutate({ slugs: [slug], retention: extendTo(instance) }, { onSuccess: () => toast.show(`${slug} extended`), onError: (e) => toast.show(detailOf(e), [], { role: 'alert' }) })
  }

  const slugs = [...selected]
  const busy = bulk.extend.isPending || bulk.setVisibility.isPending || bulk.remove.isPending
  // Extend and visibility leave the selection standing, so a second action can follow; a delete
  // takes the rows with it, so it clears.
  const refused = (e: Error) => toast.show(detailOf(e), [], { role: 'alert' })
  // Extend is a month from today, only for drops that gain by it: a drop kept forever stays so and a
  // drop with more than a month left keeps it. The toast names what it left alone.
  function extendSelected() {
    const month = extendTo(instance)
    const until = Date.now() + daysOf(month) * 86400_000
    const foreverOnes: string[] = []
    const longOnes: string[] = []
    const toExtend: string[] = []
    for (const slug of slugs) {
      const d = base.find((x) => x.slug === slug)
      if (!d) continue
      if (d.expiresAt === null || d.retention === 'forever') foreverOnes.push(slug)
      else if (new Date(d.expiresAt).getTime() > until) longOnes.push(slug)
      else toExtend.push(slug)
    }
    const notes = [...foreverOnes.map((s) => `${s} is kept forever`), ...longOnes.map((s) => `${s} already has more than a month`)]
    const said = (n: number) => [n > 0 ? `${formatCount(n, 'drop')} extended` : 'Nothing to extend', ...notes].join(' · ')
    if (toExtend.length === 0) {
      toast.show(said(0))
      return
    }
    bulk.extend.mutate({ slugs: toExtend, retention: month }, { onSuccess: () => toast.show(said(toExtend.length)), onError: refused })
  }
  function setVisibilitySelected(v: Visibility) {
    bulk.setVisibility.mutate({ slugs, visibility: v }, { onSuccess: () => toast.show(`${formatCount(slugs.length, 'drop')} now ${v}`), onError: refused })
  }
  function deleteSelected() {
    bulk.remove.mutate(
      { slugs },
      {
        onSuccess: () => {
          setDeleting(false)
          setSelected(new Set())
          toast.show(`${formatCount(slugs.length, 'drop')} deleted`)
        },
        onError: refused,
      },
    )
  }

  // An upload with no drop in the listing yet (a new drop on its way, or one whose outcome is
  // unresolved) stands first as a placeholder; once the drop is listed, its own card wears the badge.
  const cur = deploy.current
  const pendingState = cur && deploy.phase.name !== 'idle' && !base.some((d) => d.slug === cur.slug) ? deploy.stateOf(cur.slug) : undefined
  const pendingCard = dropZone && cur && pendingState ? <PendingCard slug={cur.slug} state={pendingState} folder={cur.folder} onOpen={deploy.showOutcome} onCancel={deploy.canCancel ? deploy.cancel : undefined} /> : null

  // The bar reads the member's own budget, so it waits for the own listing rather than opening on
  // an empty one; on Home that listing is the second request.
  const usage = dropZone && own.data ? usageOf(own.data, me) : null
  // Home counts from the server's total; an answer without one (an older server) falls back to
  // what is loaded, with a plus while there is more.
  const homeFallback = home.hasNextPage ? `${base.length}+` : String(base.length)
  const count = page === 'yours' && usage ? dropsShort(usage.drops) : page === 'home' ? String(homeCount.data ?? homeFallback) : String(base.length)
  const matches = (n: number, words: string) => `${n === 1 ? '1 drop matches' : `${n} drops match`} “${words}”`
  // A search's count is its own listing's total, in the words the server searched for. While the
  // answer is out, the cards on screen are the last search's, so the note says so rather than
  // pairing their count with the new words.
  const homeMatched = home.data?.pages[0]?.total
  const note =
    page === 'home'
      ? home.isPlaceholderData
        ? 'Searching…'
        : homeMatched === undefined
          ? formatCount(shown.length, 'drop')
          : homeQ
            ? matches(homeMatched, homeQ)
            : formatCount(homeMatched, 'drop')
      : q
        ? matches(shown.length, q)
        : formatCount(shown.length, 'drop')

  let results: ReactNode
  if (listing.isPending) {
    results = (
      <p role="status" className="text-sm text-muted-foreground">
        Loading drops
      </p>
    )
  } else if (listing.isError) {
    results = (
      <div className="space-y-2 rounded-card border border-danger-line bg-danger-soft p-4">
        <p role="alert" className="text-sm text-danger">
          The drops could not be loaded. {detailOf(listing.error)}
        </p>
        <Button variant="outline" onClick={() => void listing.refetch()}>
          Try again
        </Button>
      </div>
    )
  } else if (shown.length === 0 && q && !pendingCard) {
    results = (
      <EmptyBox
        icon={<Search />}
        title={`No drops match “${q}”`}
        text={page === 'yours' ? 'Search looks at drop names.' : 'Search looks at drop names and addresses.'}
        action={
          <Button variant="outline" onClick={() => setQ('')}>
            Clear search
          </Button>
        }
      />
    )
  } else if (shown.length === 0 && page === 'yours' && chip !== 'all') {
    results = (
      <EmptyBox
        icon={<Filter />}
        title="No drops match this filter"
        text={`${chip === 'public' ? 'Public' : chip === 'restricted' ? 'Restricted' : 'Private'} has nothing here right now.`}
        action={
          <Button variant="outline" onClick={() => setChip('all')}>
            Clear filter
          </Button>
        }
      />
    )
  } else if (shown.length === 0 && dropZone && !pendingCard) {
    results = <DropHero onChoose={() => deploy.chooseFolder()} onChooseZip={deploy.chooseZip} />
  } else if (shown.length === 0 && pendingCard) {
    results = <DropGrid drops={[]} me={me} page={page} states={states} pending={pendingCard} onOpen={open} />
  } else if (shown.length === 0) {
    results =
      page === 'expiring' ? (
        <EmptyBox
          icon={<Hourglass />}
          title="Nothing expires this week"
          text="Your drops are all set for more than seven days, or kept forever."
          action={
            <Link to="/yours" className="inline-flex h-9 items-center rounded-sm border border-input bg-card px-3 text-sm font-medium hover:bg-subtle focus-ring">
              See your drops
            </Link>
          }
        />
      ) : page === 'shared' ? (
        <EmptyBox icon={<Share2 />} title="Nothing has been shared with you yet." text="When a colleague invites you to one of their drops, it shows up here." />
      ) : page === 'bookmarks' ? (
        <EmptyBox icon={<Bookmark />} title="You have not bookmarked anything yet." text="Bookmark any drop, yours or a colleague's, and it shows up here. Only you can see your bookmarks." />
      ) : (
        <EmptyBox icon={<Users />} title="No drops yet." text="Nobody has dropped anything on this instance yet." />
      )
  } else if (view === 'list') {
    results = (
      <Targets
        me={me}
        render={(targets, bind) => (
          <>
            {pendingCard && <div className="mb-3 max-w-xs">{pendingCard}</div>}
            <DropList drops={shown} me={me} page={page} states={states} sort={page === 'home' ? undefined : sort} onSort={onSort} selectable={selectable} selected={selected} onSelect={setSelected} onOpen={open} onAction={onAction} dragTargets={targets} bind={bind} />
          </>
        )}
      />
    )
  } else {
    results = <Targets me={me} render={(targets, bind) => <DropGrid drops={shown} me={me} page={page} states={states} pending={pendingCard} onOpen={open} dragTargets={targets} bind={bind} />} />
  }

  return (
    <FolderDropProvider enabled={dropZone || page === 'expiring'} onDrop={(c, target) => deploy.offer(c, target)}>
      {/* Home shows no title or description (design system 1.15.0): the breadcrumb and the sidebar
          already say where you are, so the drop zone leads the page. The heading and its count stay
          for screen readers and as the focus target after navigation. */}
      <div className={cn('mb-4 flex items-start justify-between gap-3', page === 'home' && 'sm:mb-0')}>
        <div className={cn('min-w-0', page === 'home' && 'sr-only')}>
          {/* The count sits beside the heading, not in it, so the heading's name is the page's. */}
          <div className="flex flex-wrap items-baseline gap-2">
            <h1 tabIndex={-1} className="text-2xl leading-8 font-semibold tracking-[-.01em] outline-none">
              {p.title}
            </h1>
            {!listing.isPending && <span className="text-2xl leading-8 font-medium text-muted-foreground">· {count}</span>}
          </div>
          {subtitle && page !== 'home' && <p className="mt-1 text-sm text-muted-foreground">{subtitle}</p>}
        </div>
        {dropZone && (
          <Button variant="outline" size="sm" onClick={deploy.chooseZip} className="shrink-0 sm:hidden">
            Choose a zip
          </Button>
        )}
      </div>
      {dropZone && usage && base.length > 0 && <DropBar instance={instance} usage={usage} onChoose={() => deploy.chooseFolder()} onManage={() => setView('list')} />}
      <Toolbar chips={chips} chip={chip} onChip={setChip} q={q} onQ={setQ} sort={page === 'home' ? undefined : sort.key} onSort={(k) => setSort({ key: k, desc: false })} view={view} onView={setView} />
      <p role="status" aria-label="Results" className="my-3 flex min-h-8 items-center gap-2 text-xs text-muted-foreground">
        {!listing.isPending && !listing.isError && note}
      </p>
      {results}
      {page === 'home' && home.hasNextPage && (
        <div className="mt-4">
          <Button variant="outline" onClick={() => void home.fetchNextPage()} loading={home.isFetchingNextPage}>
            Load more
          </Button>
        </div>
      )}
      {viewerSlug && <Viewer slug={viewerSlug} order={shown.map((d) => d.slug)} page={page} me={me} instance={instance} />}
      {selected.size > 0 && <SelectionBar allowPrivate={instance.visibility?.allowPrivate ?? false} count={selected.size} onExtend={extendSelected} onVisibility={setVisibilitySelected} onDelete={() => setDeleting(true)} onClear={() => setSelected(new Set())} busy={busy} />}
      <Dialog
        open={deleting}
        onOpenChange={(o) => {
          if (!o) setDeleting(false)
        }}
        title={`Delete ${formatCount(slugs.length, 'drop')}`}
        description="This cannot be undone. Each address stops working within a minute, and the names become available to anyone."
        footer={
          <>
            <Button variant="outline" onClick={() => setDeleting(false)}>
              Cancel
            </Button>
            <Button variant="danger" loading={bulk.remove.isPending} onClick={deleteSelected}>
              Delete {formatCount(slugs.length, 'drop')}
            </Button>
          </>
        }
      >
        <ul className="max-h-60 overflow-auto font-mono text-label">
          {slugs.map((s) => {
            const d = shown.find((x) => x.slug === s) ?? base.find((x) => x.slug === s)
            return <li key={s}>{d ? hostOf(d) : s}</li>
          })}
        </ul>
        {bulk.remove.isError && (
          <p role="alert" className="text-sm text-danger">
            {detailOf(bulk.remove.error)}
          </p>
        )}
      </Dialog>
    </FolderDropProvider>
  )
}

