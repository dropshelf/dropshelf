import { Database, Filter, Plus, StickyNote, Users } from 'lucide-react'
import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router'
import { detailOf } from '../../api/client'
import { useRecheck, useSources } from '../../api/connectors'
import { grantKindUI, policyUI } from '../../lib/extend'
import { Slot } from '../Slot'
import { useAdminUsers } from '../../api/queries'
import type { GrantRef, SourceGrant } from '../../api/types'
import { grantName, parseRef, plural, refKey, rowKeys, sameRef, scopeWords, sortGrants, sourcePath, takesGrants } from '../../lib/connectors'
import Button from '../ui/Button'
import { Select } from '../ui/Input'
import Overlay from '../ui/Overlay'
import Tooltip from '../ui/Tooltip'
import { cn } from '../ui/cn'
import { fold } from '../admin/fold'
import { EmptyState, LoadFailed, Note, SkeletonRows } from './bits'
import GrantOverlay, { type Saved } from './GrantOverlay'
import { impactSentence, staleWords } from './impact'
import { granteeLines, peopleOf } from '../../lib/grantees'
import { GranteePicture } from './Grantee'

const th = 'whitespace-nowrap px-3 py-2 font-medium'

type Row = { source: string; grant: SourceGrant; queries: number }

/**
 * GrantsTab is the grants in one table: who may use what, what each may read, their rules and how
 * many queries run under them. On a database's page (fixed) it is that database's grants, with no
 * Source column and no filters. Without it, it is All grants: every grant of every database,
 * filtered by source and by person in the address. ?new opens the grant overlay to add one and
 * ?open=source/kind:value opens one, over whichever page this is.
 */
export default function GrantsTab({ fixed }: { fixed?: string }) {
  const every = useSources()
  // Grants are for the kinds that take them. An MCP server signs each member in and decides what they
  // see itself, so it takes none and is not offered here; nor is a kind the app does not know.
  const sources = { ...every, data: every.data?.filter((x) => takesGrants(x)) }
  const users = useAdminUsers()
  const [params, setParams] = useSearchParams()
  const navigate = useNavigate()
  const location = useLocation()
  const { saved, added } = (location.state as { saved?: Saved; added?: string } | null) ?? {}
  // Right after a database is added the next step is one key away: Add grant takes the focus, once.
  const led = useRef(false)
  const [ringKey, setRingKey] = useState<string | null>(saved?.ring ? `${saved.source}/${refKey(saved.ring)}` : null)
  // Where the focus returns when a grant window closes: the saved row, else the row or button that opened it.
  const backTo = useRef<string | null>(null)
  const people = useMemo(() => peopleOf(users.data?.items), [users.data])

  const source = fixed ?? params.get('source') ?? ''
  const who = fixed ? '' : (params.get('who') ?? '')
  const opening = params.get('open')
  const adding = params.has('new')

  const all: Row[] = useMemo(
    () =>
      [...(sources.data ?? [])]
        .sort((a, b) => a.name.localeCompare(b.name))
        .flatMap((s) =>
          sortGrants(s.grants).map((g) => ({
            source: s.name,
            grant: g,
            queries: s.usage?.grantQueries.find((q) => q.id === g.id)?.queries ?? 0,
          })),
        ),
    [sources.data],
  )
  const rows = all.filter((r) => (!source || r.source === source) && (!who || refKey(r.grant) === who))
  const kindOf = (name: string) => sources.data?.find((x) => x.name === name)?.kind
  // With one source on the page, its own or chosen in the filter, the column says what its kind's grants admit.
  const fixedKind = fixed || source ? kindOf(fixed ?? source) : undefined
  const filtered = !fixed && !!(source || who)
  const grantees = sortGrants(
    all
      .filter((r) => !source || r.source === source)
      .map((r) => ({ kind: r.grant.kind, value: r.grant.value }) as GrantRef)
      .filter((r, i, a) => a.findIndex((x) => sameRef(x, r)) === i),
  )

  const setFilter = (k: string, v: string) => {
    const p = new URLSearchParams(params)
    if (v) p.set(k, v)
    else p.delete(k)
    if (k === 'source') p.delete('who')
    setParams(p)
  }
  const openWindow = (extra: Record<string, string>, focusNote = false) => {
    const p = new URLSearchParams(params)
    p.delete('new')
    p.delete('open')
    for (const [k, v] of Object.entries(extra)) p.set(k, v)
    navigate({ search: p.toString() }, { state: focusNote ? { focusNote: true } : undefined })
  }
  const closeWindow = (state?: { saved: Saved }) => {
    const p = new URLSearchParams(params)
    p.delete('new')
    p.delete('open')
    if (state) {
      const key = state.saved.ring ? `${state.saved.source}/${refKey(state.saved.ring)}` : null
      setRingKey(key)
      // A save that needs attention gives the focus to its notice, otherwise to the saved row.
      const i = state.saved.impact
      backTo.current = state.saved.recheckError || i?.unchecked || i?.stale ? '@notice' : key
    }
    navigate({ search: p.toString() }, { state })
  }
  const returnFocus = () => {
    const key = backTo.current ?? opening
    if (key === '@notice') return document.querySelector<HTMLElement>('[data-saved-alert]')
    const row = key ? document.querySelector<HTMLElement>(`[data-grant="${CSS.escape(key)}"]`) : null
    return row ?? document.querySelector<HTMLElement>('[data-add-grant]')
  }

  const openRef = opening ? (() => {
    const i = opening.indexOf('/')
    return { source: opening.slice(0, i), ref: parseRef(opening.slice(i + 1)) }
  })() : null
  const noSources = sources.data?.length === 0
  const focusNote = (location.state as { focusNote?: boolean } | null)?.focusNote

  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-3">
        {fixed && <p className="text-label text-text-muted">{sources.data ? plural(rows.length, 'grant') : ''}</p>}
        {!fixed && <label className="flex items-center gap-2 text-label">
          <span className="text-text-muted">Source</span>
          <Select aria-label="Source" className="h-8" value={source} onChange={(e) => setFilter('source', e.target.value)}>
            <option value="">Any</option>
            {(sources.data ?? []).map((s) => (
              <option key={s.id} value={s.name}>
                {s.name}
              </option>
            ))}
          </Select>
        </label>}
        {!fixed && <label className="flex items-center gap-2 text-label">
          <span className="text-text-muted">Who</span>
          <Select aria-label="Who" className="h-8" value={who} onChange={(e) => setFilter('who', e.target.value)}>
            <option value="">Any</option>
            {grantees.map((r) => (
              <option key={refKey(r)} value={refKey(r)}>
                {r.kind === 'email' ? r.value : grantKindUI(r.kind).short(r.value ?? '')}
              </option>
            ))}
          </Select>
        </label>}
        {!noSources && (fixed ? rows.length > 0 : all.length > 0) && (
          <Button data-add-grant="" className="ml-auto" onClick={() => {
            backTo.current = null
            openWindow({ new: '' })
          }}>
            <Plus aria-hidden="true" />
            Add grant
          </Button>
        )}
      </div>
      {!fixed && <p className="text-label text-text-muted">{sources.data ? (filtered ? `${plural(rows.length, 'grant')} ${rows.length === 1 ? 'matches' : 'match'}` : plural(all.length, 'grant')) : ''}</p>}
      <Slot name="grants.notice" kinds={[...new Set((fixed ? rows : all).map((r) => r.grant.kind))]} />
      {saved && <SavedNotice key={location.key} saved={saved} onPage={!!fixed} />}
      {sources.isPending && <SkeletonRows label="Loading grants" rows={5} />}
      {sources.isError && <LoadFailed what="The grants could not be loaded." detail={detailOf(sources.error)} onRetry={() => void sources.refetch()} />}
      {noSources && (
        <EmptyState
          icon={<Database aria-hidden="true" />}
          title="No databases or APIs yet"
          help="A grant is given on a database or an HTTP API."
          action={<Button onClick={() => navigate('/admin/connectors/new')}>Add database</Button>}
        />
      )}
      {sources.data && !noSources && rows.length === 0 && (
        fixed ? (
          <EmptyState
            icon={<Users aria-hidden="true" />}
            title="Admins only until you add a grant"
            action={
              <Button
                data-add-grant=""
                ref={(el) => {
                  if (!el || !added || led.current) return
                  led.current = true
                  el.focus()
                }}
                onClick={() => openWindow({ new: '' })}
              >
                Add grant
              </Button>
            }
          />
        ) : source && !who && all.every((r) => r.source !== source) ? (
          <EmptyState
            icon={<Users aria-hidden="true" />}
            title={`${source} has no grants yet`}
            help={`Only admins can use ${source} until you add a grant.`}
            action={<Button onClick={() => openWindow({ new: '' })}>Add grant</Button>}
          />
        ) : all.length === 0 ? (
          <EmptyState
            icon={<Users aria-hidden="true" />}
            title="No grants yet"
            help="Only admins can use your sources until you add a grant."
            action={<Button onClick={() => openWindow({ new: '' })}>Add grant</Button>}
          />
        ) : (
          <EmptyState icon={<Filter aria-hidden="true" />} title="No grants match these filters" action={<Button variant="secondary" onClick={() => setParams(new URLSearchParams())}>Clear filters</Button>} />
        )
      )}
      {rows.length > 0 && (
        <div className={fold.wrap}>
          <table aria-label="Grants" className={cn(fold.table, 'min-w-3xl')}>
            <thead className={fold.thead}>
              <tr>
                {!fixed && <th scope="col" className={th}>Source</th>}
                <th scope="col" className={th}>Who</th>
                <th scope="col" className={th}>{fixedKind === 'http' ? 'What they may call' : 'What they may read'}</th>
                <th scope="col" className={th}>Rules</th>
                <th scope="col" className={`${th} text-right`}>Queries</th>
              </tr>
            </thead>
            <tbody className={fold.tbody}>
              {rows.map((r) => {
                const key = `${r.source}/${refKey(r.grant)}`
                const nm = grantName(r.grant, r.source)
                const lines = granteeLines(r.grant, people)
                const ringed = ringKey === key
                return (
                  <tr key={key} className={cn(fold.row, ringed && 'bg-accent-soft')}>
                    {!fixed && <td className={cn('px-3 py-1.5 font-mono text-label', fold.meta)}>{r.source}</td>}
                    <td className={cn('px-3 py-1.5 @max-[720px]:order-first', fold.main)}>
                      <div className="flex items-center gap-2">
                        <GranteePicture r={r.grant} people={people} />
                        <div className="min-w-0">
                          <span className="flex items-center gap-1">
                            <button
                              type="button"
                              data-grant={key}
                              aria-label={nm}
                              onKeyDown={rowKeys('data-grant')}
                              onClick={() => {
                                setRingKey(null)
                                backTo.current = key
                                openWindow({ open: key })
                              }}
                              className="truncate text-left text-label font-medium outline-none after:absolute after:inset-0 after:content-[''] focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-focus"
                            >
                              {lines.name}
                            </button>
                            {r.grant.note && <NoteMark name={nm} note={r.grant.note} onOpen={() => openWindow({ open: key }, true)} />}
                          </span>
                          <span className="block truncate text-xs text-text-muted">{lines.line2}</span>
                        </div>
                      </div>
                    </td>
                    <td className={cn('px-3 py-1.5 text-label', fold.meta)}>{scopeWords(r.grant, kindOf(r.source))}</td>
                    <td className={cn('px-3 py-1.5 text-label', fold.meta)} aria-label={`${policyUI(r.grant.policy).title}; ${r.grant.visibility === 'restricted' ? 'restricted and private drops only' : 'any drop'}`}>
                      <span className="block">{policyUI(r.grant.policy).title}</span>
                      <span className="flex items-center gap-1 text-xs text-text-muted">
                        {r.grant.visibility === 'restricted' && <Users className="size-3.5" aria-hidden="true" />}
                        {r.grant.visibility === 'restricted' ? 'Restricted only' : 'Any drop'}
                      </span>
                    </td>
                    <td className={cn('px-3 py-1.5 text-right font-mono text-label tabular-nums', fold.end)}>
                      {r.queries > 0 ? (
                        <Link
                          to={fixed ? `${sourcePath(r.source, 'queries')}?under=${encodeURIComponent(refKey(r.grant))}` : `/admin/connectors/queries?source=${encodeURIComponent(r.source)}&under=${encodeURIComponent(refKey(r.grant))}`}
                          aria-label={`${plural(r.queries, 'query', 'queries')} run under ${nm}`}
                          className="relative z-10 underline-offset-2 hover:underline focus-ring"
                        >
                          {r.queries}
                        </Link>
                      ) : (
                        <span className="text-faint">0</span>
                      )}
                      <span aria-hidden="true" className={cn(fold.onPhone, 'font-sans text-xs text-text-muted')}> {r.queries === 1 ? 'query' : 'queries'}</span>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
      {(adding || openRef) && sources.isPending && (
        <Overlay title={adding ? 'Add grant' : 'Edit grant'} onRequestClose={() => closeWindow()}>
          <p role="status" className="sr-only">
            Loading the grant
          </p>
          {[0, 1, 2].map((i) => (
            <div key={i} aria-hidden="true" className="mb-2 h-4 rounded-sm bg-sunken" />
          ))}
        </Overlay>
      )}
      {(adding || openRef) && sources.data && (
        <GrantOverlay
          key={opening ?? `new:${source}`}
          sources={sources.data}
          sourceName={openRef?.source ?? (source || undefined)}
          fixed={!!fixed}
          open={openRef?.ref}
          users={users.data?.items ?? []}
          people={people}
          focusNote={focusNote}
          onClose={() => closeWindow()}
          onSaved={(s) => closeWindow({ saved: s })}
          onReload={() => sources.refetch().then((r) => r.data)}
          returnFocus={returnFocus}
        />
      )}
    </div>
  )
}

/** NoteMark is a grant's or a query's note, shown subtly: an icon whose tooltip is the note. */
export function NoteMark({ name, note, onOpen }: { name: string; note: string; onOpen: () => void }) {
  const id = useId()
  return (
    <>
      <Tooltip label={note.length > 120 ? `${note.slice(0, 117)}…` : note}>
        <button type="button" aria-label={`Note on ${name}`} aria-describedby={id} onClick={onOpen} className="relative z-10 grid size-5 shrink-0 place-items-center rounded-sm text-faint hover:bg-hover hover:text-text focus-ring">
          <StickyNote className="size-3.5" aria-hidden="true" />
        </button>
      </Tooltip>
      <span id={id} hidden>
        {note}
      </span>
    </>
  )
}

/**
 * SavedNotice says what a grant save did (design connectors.md, The impact): the lead, then the
 * blocked queries as a link to them, what runs again, and for an old or missing catalog a warning
 * with Check again. A re-check that could not run is an alert that takes the focus.
 */
function SavedNotice({ saved, onPage }: { saved: Saved; onPage: boolean }) {
  const recheck = useRecheck()
  const [checked, setChecked] = useState<string | null>(null)
  const alertRef = useRef<HTMLDivElement>(null)
  const i = saved.impact
  useEffect(() => {
    if (saved.recheckError || i?.unchecked || i?.stale) alertRef.current?.focus()
  }, [saved, i])
  const again = (
    <Button
      size="sm"
      variant="secondary"
      loading={recheck.isPending}
      onClick={() =>
        recheck.mutate(saved.sourceId, {
          onSuccess: (r) => setChecked(r.recheckError ? `${r.recheckError}` : `Checked again. ${impactSentence(r.impact)}`),
          onError: (e) => setChecked(`Checking again failed too. ${detailOf(e)}`),
        })
      }
    >
      Check again
    </Button>
  )
  if (checked) {
    return (
      <p role="status" className="text-label">
        {checked}
      </p>
    )
  }
  if (saved.recheckError) {
    return (
      <div ref={alertRef} data-saved-alert="" tabIndex={-1} role="alert" className="outline-none">
        <Note tone="danger">
          <p>
            {saved.notice} {saved.recheckError}
          </p>
          {again}
        </Note>
      </div>
    )
  }
  const blocked = i?.blocked ?? 0
  const words = (
    <>
      {saved.notice}
      {blocked > 0 && (
        <>
          {' '}
          <Link to={onPage ? `${sourcePath(saved.source, 'queries')}?state=blocked` : `/admin/connectors/queries?${new URLSearchParams({ state: 'blocked', source: saved.source })}`} className="text-accent-text underline underline-offset-2 focus-ring">
            {`${plural(blocked, 'query', 'queries')} ${blocked === 1 ? 'was' : 'were'} blocked`}
          </Link>
          {i?.restored ? ` and ${i.restored} ${i.restored === 1 ? 'runs' : 'run'} again.` : '.'}
        </>
      )}
      {blocked === 0 && i?.restored ? ` ${plural(i.restored, 'blocked query', 'blocked queries')} ${i.restored === 1 ? 'runs' : 'run'} again.` : ''}
      {blocked === 0 && !i?.restored && !i?.unchecked && saved.noBlocks && i ? ' No queries were blocked.' : ''}
    </>
  )
  if (i?.unchecked || i?.stale) {
    return (
      <div ref={alertRef} data-saved-alert="" tabIndex={-1} role="status" className="outline-none">
        <Note tone="warning">
          <p>
            {words}
            {i.unchecked ? ` ${plural(i.unchecked, 'query', 'queries')} could not be checked, since ${saved.source} did not list ${i.unchecked === 1 ? 'its' : 'its'} tables, and ${i.unchecked === 1 ? 'is' : 'are'} blocked until a check succeeds. They are checked again in the background, three times at most.` : ''}
            {staleWords(i, saved.source)}
          </p>
          {again}
        </Note>
      </div>
    )
  }
  return (
    <p role="status" className="text-label">
      {words}
    </p>
  )
}
