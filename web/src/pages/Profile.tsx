import { Camera, Layers, Mail, Pencil, Plus, Search, Trash2, Upload } from 'lucide-react'
import { useId, useMemo, useRef, useState, type ChangeEvent, type FormEvent } from 'react'
import { flushSync } from 'react-dom'
import { Link, useNavigate, useParams } from 'react-router'
import { ApiError, detailOf } from '../api/client'
import { useInstance, useMe, useRemoveAvatar, useUpdateBio, useUploadAvatar, useUser, useUserDrops } from '../api/queries'
import type { Profile as ProfileT, User } from '../api/types'
import NotFound from '../components/NotFound'
import PhotoCrop from '../components/profile/PhotoCrop'
import DropGrid from '../components/drops/DropGrid'
import DropList from '../components/drops/DropList'
import Toolbar from '../components/drops/Toolbar'
import { cardStateOf, type CardState, type OpenWhere } from '../components/drops/state'
import Avatar from '../components/ui/Avatar'
import Button from '../components/ui/Button'
import { cn } from '../components/ui/cn'
import EmptyState from '../components/ui/EmptyState'
import { Textarea } from '../components/ui/Input'
import * as Menu from '../components/ui/Menu'
import { useDebounced } from '../hooks/useDebounced'
import { useStored } from '../hooks/useStored'
import { byteLength, formatCount } from '../lib/format'
import { firstName } from '../lib/people'

/**
 * capOf is the upload limit as a sentence, rounded down. Rounding down is the whole point: this line
 * is a promise about what the server will take, and a cap of 2097152 bytes read back as "2.1 MB"
 * would be a promise the server breaks with a 413 on a file of exactly that size. Decimal units,
 * which is what formatBytes and the deploy limits already mean by MB.
 */
function capOf(bytes: number): string {
  return bytes >= 1_000_000 ? `${Math.floor(bytes / 1_000_000)} MB` : `${Math.floor(bytes / 1000)} kB`
}

// The header's parts rise 6px into place on arrival, a few tens of milliseconds apart, and the bio's
// box does the same when it opens. Nothing moves with reduced motion.
const rise = 'animate-in fade-in slide-in-from-bottom-1.5 fill-mode-both duration-[320ms] ease-[cubic-bezier(.2,.8,.2,1)] motion-reduce:animate-none'

const NO_SELECTION = new Set<string>()

// The round button on the photo, 32px to the eye and 44px to a finger: on a touch screen an invisible
// ring widens it.
const photoButton =
  "absolute -right-0.5 -bottom-0.5 grid size-8 place-items-center rounded-full border border-secondary-line bg-card text-foreground shadow-sm transition-colors duration-[120ms] hover:bg-pressed focus-ring disabled:opacity-60 data-[state=open]:bg-pressed [@media(pointer:coarse)]:after:absolute [@media(pointer:coarse)]:after:-inset-1.5 [@media(pointer:coarse)]:after:rounded-full [@media(pointer:coarse)]:after:content-['']"

/**
 * Profile is one member's page (design/components/profile.md): the person at full scale, with their
 * picture, name, the facts the profile answer carries and their bio, then their drops as this reader
 * may see them. On the reader's own page nothing is a form until they ask: the button on the photo
 * opens the file chooser, or a menu of Upload photo and Remove photo once there is an uploaded photo
 * to remove; a chosen file opens the crop step before it is sent. Edit bio turns the bio into its box
 * in place.
 *
 * Bookmarks are never shown here, and never asked for. They are private, and the privacy is the
 * server's: /api/v1/me/bookmarks reads the member off the session and never off a parameter.
 *
 * The member's drops come from /api/v1/users/{id}/drops rather than from the caller's own list
 * filtered here, because visibility is the server's decision: that route answers with what the asking
 * member may see, which is not what the owner may see. Nothing is filtered in this browser.
 *
 * The uploaded picture wins over the identity provider's, and initials stand in when there is
 * neither. The picture's URL is always the server's own avatarUrl, hash and all; it is never built
 * here, because only the server knows whether there is a picture and which version of it is current.
 */
export default function Profile() {
  const { id = '' } = useParams()
  const user = useUser(id)
  const me = useMe()
  const instance = useInstance()

  if (user.isPending || me.isPending || instance.isPending) return <HeaderSkeleton />
  if (user.isError && user.error instanceof ApiError && user.error.status === 404) {
    return <NotFound what="member" />
  }
  if (user.isError) return <p role="alert" className="text-danger">This profile could not be loaded. {detailOf(user.error)}</p>
  if (me.isError || instance.isError) return <p role="alert" className="text-danger">Your account could not be loaded.</p>

  const u = user.data
  return (
    <div>
      {/* Keyed by the member, so walking from one profile to another never carries an open editor or
          a half-typed bio across. */}
      <Identity key={u.id} u={u} own={u.id === me.data.id} maxBio={instance.data.profiles.maxBioBytes} maxAvatar={instance.data.profiles.maxAvatarBytes} />
      <MemberDrops key={`drops-${u.id}`} u={u} me={me.data} />
    </div>
  )
}

/** HeaderSkeleton holds the header's place while the three requests land, so the page does not jump. */
function HeaderSkeleton() {
  return (
    <div role="status" className="grid grid-cols-[auto_minmax(0,1fr)] items-start gap-6 pb-10 max-sm:grid-cols-1 max-sm:gap-4 max-sm:pb-8">
      <span className="sr-only">Loading</span>
      <span aria-hidden="true" className="size-24 rounded-full bg-muted max-sm:size-20" />
      <span aria-hidden="true" className="grid gap-3 pt-1">
        <span className="h-9 w-64 max-w-full rounded-sm bg-muted" />
        <span className="h-4 w-80 max-w-full rounded-sm bg-muted" />
      </span>
    </div>
  )
}

/**
 * Identity is the header: the picture at 96px, the name at type-h1 (the one page title that is not
 * type-h2), the facts with their icons and the bio at 16px. On the reader's own page it also holds
 * the picture menu and the bio's in-place editor.
 */
function Identity({ u, own, maxBio, maxAvatar }: { u: ProfileT; own: boolean; maxBio: number; maxAvatar: number }) {
  const nameId = useId()
  const bioId = useId()
  const ruleId = useId()
  const updateBio = useUpdateBio()
  const upload = useUploadAvatar()
  const remove = useRemoveAvatar()
  const file = useRef<HTMLInputElement>(null)
  const box = useRef<HTMLTextAreaElement>(null)
  const editButton = useRef<HTMLButtonElement>(null)
  // The file being cropped, between choosing it and uploading it.
  const [chosen, setChosen] = useState<File | null>(null)
  // null means the bio is shown, not edited. Anything else is the box's text, the empty string included.
  const [draft, setDraft] = useState<string | null>(null)

  const picture = u.avatarUrl ?? u.picture
  // Counted in bytes and trimmed first, because that is how the server counts and what it stores.
  const typed = (draft ?? '').trim()
  const used = byteLength(typed)
  const left = maxBio - used
  const changed = draft !== null && typed !== u.bio
  const tooLong = left < 0

  // Opening renders the box before the focus call, which flushSync guarantees from an event handler.
  function edit() {
    flushSync(() => setDraft(u.bio))
    const el = box.current
    if (el) {
      el.focus()
      el.setSelectionRange(el.value.length, el.value.length)
    }
  }
  function close() {
    flushSync(() => setDraft(null))
    editButton.current?.focus()
  }
  function save(e: FormEvent) {
    e.preventDefault()
    if (!changed || tooLong) return
    // The hook waits for the profile to be read again, so the bio shown afterwards is the server's.
    updateBio.mutate(typed, { onSuccess: () => close() })
  }

  // A chosen file goes to the crop step first. The value is cleared afterwards so that choosing the
  // same file twice opens it twice: a file input fires no change event when the file has not changed.
  function chooseFile(e: ChangeEvent<HTMLInputElement>) {
    const f = e.target.files?.[0]
    if (f) {
      upload.reset()
      setChosen(f)
    }
    e.target.value = ''
  }
  const rule = `PNG, JPEG or WebP, up to ${capOf(maxAvatar)}.`

  let bio = null
  if (own && draft !== null) {
    bio = (
      <form onSubmit={save} noValidate className={cn('grid max-w-[640px] min-w-0 gap-2', rise)}>
        <label htmlFor={bioId} className="sr-only">
          Bio
        </label>
        <Textarea
          id={bioId}
          ref={box}
          value={draft}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Escape' && !updateBio.isPending) {
              e.stopPropagation()
              close()
            }
          }}
          rows={4}
          invalid={tooLong}
          aria-describedby={`${bioId}-count`}
          placeholder="A line or two on what you work on"
          className="block w-full"
        />
        {/* The count waits until the bio changes, and leads with what is left. */}
        {tooLong ? (
          <p id={`${bioId}-count`} role="alert" className="text-xs text-danger">
            This bio is too long by {-left} bytes.
          </p>
        ) : (
          <p id={`${bioId}-count`} aria-live="polite" className="text-xs text-muted-foreground">
            {changed && `${left} bytes left.${used !== typed.length ? ' Accented and non-Latin letters count as more than one.' : ''}`}
          </p>
        )}
        {updateBio.isError && (
          <p role="alert" className="text-sm text-danger">
            {detailOf(updateBio.error)}
          </p>
        )}
        <div className="flex justify-end gap-2">
          <Button variant="outline" onClick={close} disabled={updateBio.isPending}>
            Cancel
          </Button>
          <Button type="submit" disabled={!changed || tooLong} loading={updateBio.isPending}>
            Save bio
          </Button>
        </div>
      </form>
    )
  } else if (u.bio) {
    bio = (
      // Edit bio follows the bio's last word on the same line, inline, so it sits right by a short bio
      // and wraps with a long one; the bio keeps its width cap, so it never runs across the page.
      <p className="text-base whitespace-pre-wrap break-words">
        {u.bio}
        {own && (
          <>
            {' '}
            <Button ref={editButton} variant="ghost" size="sm" onClick={edit} className="ml-1 inline-flex -translate-y-px align-middle whitespace-nowrap">
              <Pencil aria-hidden="true" />
              Edit bio
            </Button>
          </>
        )}
      </p>
    )
  } else if (own) {
    bio = (
      <button
        ref={editButton}
        type="button"
        onClick={edit}
        className="flex w-full max-w-[520px] items-center gap-3 rounded-card border border-dashed border-input px-4 py-3 text-left transition-colors duration-[120ms] hover:border-input-hover hover:bg-card focus-ring"
      >
        <Plus aria-hidden="true" className="size-4 shrink-0 text-brand" />
        <span>
          <span className="block font-semibold">Add a bio</span>
          <span className="block text-label text-muted-foreground">A line or two on what you work on. Colleagues see it here.</span>
        </span>
      </button>
    )
  }

  return (
    <section aria-labelledby={nameId} className="grid grid-cols-[auto_minmax(0,1fr)] items-start gap-6 pb-10 max-sm:grid-cols-1 max-sm:gap-4 max-sm:pb-8">
      <div className={cn('relative w-24 max-sm:w-20', rise)}>
        <Avatar name={u.name} email={u.email} src={picture ?? null} size={96} />
        {own && (
          <>
            {u.avatarUrl ? (
              <Menu.Root>
                <Menu.Trigger asChild>
                  <button type="button" aria-label="Change photo" title="Change photo" className={photoButton}>
                    <Camera aria-hidden="true" className="size-4" />
                  </button>
                </Menu.Trigger>
                <Menu.Content align="start" className="w-64">
                  {/* Disabled while the PUT is in flight: a second choice in that window would be a
                      second overlapping upload. */}
                  <Menu.Item disabled={upload.isPending} aria-describedby={ruleId} onSelect={() => file.current?.click()}>
                    <Upload aria-hidden="true" className="size-4" />
                    Upload photo
                  </Menu.Item>
                  <Menu.Item disabled={remove.isPending} onSelect={() => remove.mutate()}>
                    <Trash2 aria-hidden="true" className="size-4" />
                    Remove photo
                  </Menu.Item>
                  {/* The types and the size are the server's own, read from the instance answer, so
                      this line cannot drift into offering an upload the server would refuse. */}
                  <p id={ruleId} className="mt-1 border-t px-2 pt-2 pb-1 text-xs text-muted-foreground">
                    {rule}
                  </p>
                </Menu.Content>
              </Menu.Root>
            ) : (
              // With no uploaded photo there is nothing to remove, so the button opens the file
              // chooser itself rather than a menu of one item. The identity provider's picture is not
              // this member's to remove either. The rule is said in the crop step.
              <button
                type="button"
                aria-label="Upload photo"
                title="Upload photo"
                aria-describedby={ruleId}
                disabled={upload.isPending}
                onClick={() => file.current?.click()}
                className={photoButton}
              >
                <Camera aria-hidden="true" className="size-4" />
                <span id={ruleId} className="sr-only">
                  {rule}
                </span>
              </button>
            )}
            <input ref={file} type="file" aria-label="Choose a photo" accept="image/png,image/jpeg,image/webp" tabIndex={-1} className="hidden" disabled={upload.isPending} onChange={chooseFile} />
            {chosen && (
              <PhotoCrop
                key={`${chosen.name}-${chosen.lastModified}-${chosen.size}`}
                file={chosen}
                maxBytes={maxAvatar}
                pending={upload.isPending}
                error={upload.isError ? detailOf(upload.error) : null}
                onCancel={() => setChosen(null)}
                onSave={(f) => upload.mutate(f, { onSuccess: () => setChosen(null) })}
              />
            )}
          </>
        )}
      </div>
      <div className={cn('min-w-0 delay-50', rise)}>
        <h1 id={nameId} tabIndex={-1} className="text-4xl leading-11 font-semibold tracking-[-.015em] break-words outline-none max-sm:text-2xl max-sm:leading-8">
          {u.name || u.email}
        </h1>
        <ul className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-muted-foreground">
          <li className="inline-flex min-w-0 items-center gap-1.5 break-all">
            <Mail aria-hidden="true" className="size-4 shrink-0" />
            <a href={`mailto:${u.email}`} className="rounded-sm text-muted-foreground no-underline hover:text-foreground hover:underline hover:underline-offset-3 focus-ring">
              {u.email}
            </a>
          </li>
        </ul>
        {bio && <div className="mt-4 max-w-[64ch]">{bio}</div>}
        {upload.isPending && (
          <p role="status" className="mt-2 text-xs text-muted-foreground">
            Uploading your photo
          </p>
        )}
        {/* An upload refused while cropping is said in the crop step, which stays open for another try. */}
        {upload.isError && !chosen && (
          <p role="alert" className="mt-2 text-sm text-danger">
            {detailOf(upload.error)}
          </p>
        )}
        {remove.isError && (
          <p role="alert" className="mt-2 text-sm text-danger">
            {detailOf(remove.error)}
          </p>
        )}
      </div>
    </section>
  )
}

/**
 * MemberDrops is the member's drops as this reader may see them, under a section heading so the page
 * keeps one h1, with the toolbar's right half: search (the route's q, which matches addresses) and
 * Grid or List, the same choice as the dashboard's. The route keeps its own order and has no sort.
 * It answers with what the asking member may see, which is why a member with restricted drops can
 * read as empty here, and the sentence says which of the two it is.
 */
function MemberDrops({ u, me }: { u: ProfileT; me: User }) {
  const headingId = useId()
  const navigate = useNavigate()
  const own = u.id === me.id
  const [q, setQ] = useState('')
  const [view, setView] = useStored<'grid' | 'list'>('od.view', 'grid', { read: (r) => (r === '"grid"' ? 'grid' : r === '"list"' ? 'list' : undefined), write: (v) => JSON.stringify(v) })
  // The words go out once the typing pauses, trimmed and lowercased, so one search is one request.
  const words = useDebounced(q.trim().toLowerCase(), 250)
  const drops = useUserDrops(u.id, words)
  const items = useMemo(() => drops.data?.pages.flatMap((p) => p.items) ?? [], [drops.data])
  // A waiting version is the server's to say, and shows on the reader's own cards and rows.
  const states = useMemo(() => {
    const out: Record<string, CardState> = {}
    for (const d of items) {
      const s = d.owner.id === me.id ? cardStateOf(d, undefined) : undefined
      if (s) out[d.slug] = s
    }
    return out
  }, [items, me.id])
  // Your own profile reads like your own pages (the live version on a row's second line), a
  // colleague's like Home (the owner chip there).
  const page = own ? 'yours' : 'home'

  function open(slug: string, where: OpenWhere) {
    void navigate(`/drops/${encodeURIComponent(slug)}${where === 'overview' ? '' : `#${where}`}`, { state: { page } })
  }

  const note = drops.isPlaceholderData
    ? 'Searching…'
    : words
      ? `${items.length === 1 ? '1 drop matches' : `${items.length} drops match`} “${words}”`
      : formatCount(items.length, 'drop')

  let results
  if (drops.isPending) {
    results = (
      <p role="status" className="text-sm text-muted-foreground">
        Loading drops
      </p>
    )
  } else if (drops.isError) {
    results = (
      <div className="space-y-2 rounded-card border border-danger-line bg-danger-soft p-4">
        <p role="alert" className="text-sm text-danger">
          The drops could not be loaded. {detailOf(drops.error)}
        </p>
        <Button variant="outline" onClick={() => void drops.refetch()}>
          Try again
        </Button>
      </div>
    )
  } else if (items.length === 0 && words) {
    results = (
      <EmptyState
        icon={<Search />}
        title={`No drops match “${words}”`}
        text="Search looks at drop addresses."
        action={
          <Button variant="outline" onClick={() => setQ('')}>
            Clear search
          </Button>
        }
      />
    )
  } else if (items.length === 0 && own) {
    results = (
      <EmptyState
        icon={<Layers />}
        title="You have no drops yet."
        text="Drop a folder on Your drops and it shows up here too."
        action={
          <Link to="/yours" className="inline-flex h-9 items-center rounded-sm border border-input bg-card px-3 text-sm font-medium no-underline hover:bg-subtle focus-ring">
            Go to Your drops
          </Link>
        }
      />
    )
  } else if (items.length === 0) {
    results = <EmptyState icon={<Layers />} title={`${firstName(u)} has no drops you can see.`} text="Private drops, and drops shared with other people only, don't show here." />
  } else if (view === 'list') {
    results = (
      <DropList
        drops={items}
        me={me}
        page={page}
        states={states}
        selectable={false}
        selected={NO_SELECTION}
        onSelect={() => {}}
        onOpen={open}
        // Publish opens Versions, as everywhere; Extend opens Keep online, where the time badge leads.
        onAction={(slug, action) => open(slug, action === 'publish' ? 'versions' : 'keep')}
      />
    )
  } else {
    results = <DropGrid drops={items} me={me} page={page} states={states} onOpen={open} />
  }

  return (
    <section aria-labelledby={headingId}>
      <div className="mb-4 flex flex-wrap items-center justify-between gap-3">
        {/* The count sits in the heading, after a divider: on a colleague's page it is what this reader
            may see, not all they own. The heading's name says it in words, "Drops, 12 you can see". */}
        <h2
          id={headingId}
          aria-label={`Drops, ${u.dropCount.toLocaleString('en-GB')}${own ? '' : ' you can see'}`}
          className="flex items-center gap-2.5 text-xl leading-7 font-semibold"
        >
          Drops
          <span aria-hidden="true" className="h-5 w-px bg-border" />
          <span className="font-mono text-base font-medium text-muted-foreground tabular-nums">{u.dropCount.toLocaleString('en-GB')}</span>
        </h2>
        {/* No tools for a member with nothing to search or lay out. */}
        {(u.dropCount > 0 || q !== '') && (
          <div className="max-sm:w-full">
            <Toolbar q={q} onQ={setQ} view={view} onView={setView} />
          </div>
        )}
      </div>
      {/* The count is said to screen readers only: the heading already shows it once. */}
      <p role="status" aria-label="Results" className="sr-only">
        {!drops.isPending && !drops.isError && note}
      </p>
      {results}
      {drops.hasNextPage && (
        <div className="mt-4">
          <Button variant="outline" onClick={() => void drops.fetchNextPage()} loading={drops.isFetchingNextPage}>
            Load more
          </Button>
        </div>
      )}
    </section>
  )
}
