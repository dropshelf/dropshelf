import { Trash2 } from 'lucide-react'
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react'
import { ApiError, detailOf } from '../../api/client'
import { useInstance } from '../../api/queries'
import { grantsDryRun, useCatalog, useQueryApprovals, useTestFields, useUpdateSource } from '../../api/connectors'
import type { AdminUser, ConnectorSource, GrantRef, Impact, ScopeEntry, SourceGrant } from '../../api/types'
import { NOTE_MAX, driverName, grantName, noteLength, plural, refKey, sameRef, whoName, sourceKind } from '../../lib/connectors'
import Button from '../ui/Button'
import { Select } from '../ui/Input'
import Overlay from '../ui/Overlay'
import { FieldError, Note } from './bits'
import { policyList, policyUI } from '../../lib/extend'
import { Slot } from '../Slot'
import { granteeLines } from '../../lib/grantees'
import { GranteePicture } from './Grantee'
import { dryRunLine } from './impact'
import NoteField from './NoteField'
import { pathsComplete, pathsOf } from '../../lib/httpForm'
import PathsStep from './PathsStep'
import Radios from './Radios'
import ScopeTree from './ScopeTree'
import WhoPicker from './WhoPicker'

/**
 * Saved is what the tab says after a save: its lead sentence, what the re-check did, and which row
 * to ring. recheckError is a re-check that could not run, for an alert with Check again.
 */
export type Saved = { notice: string; source: string; sourceId: string; ring?: GrantRef; impact?: Impact | null; recheckError?: string; noBlocks?: boolean }

type Draft = { all: boolean; entries: ScopeEntry[]; policy: string; visibility: 'any' | 'restricted'; note: string }

const fresh: Draft = { all: false, entries: [], policy: 'open', visibility: 'any', note: '' }

function draftOf(g: SourceGrant): Draft {
  return { all: g.all, entries: g.scope ?? [], policy: g.policy ?? 'open', visibility: g.visibility ?? 'any', note: g.note ?? '' }
}

/** grantOf is the draft as a grant. api is a source whose grant names paths: a row left empty there is not sent. */
function grantOf(who: GrantRef, d: Draft, id?: string, api = false): SourceGrant {
  const g: SourceGrant = { ...(id ? { id } : {}), kind: who.kind as SourceGrant['kind'], value: who.value ?? '', all: d.all, policy: d.policy, visibility: d.visibility }
  if (!d.all) g.scope = api ? pathsOf({ scope: d.entries }) : d.entries
  if (d.note.trim()) g.note = d.note.trim()
  return g
}

const sameDraft = (a: Draft, b: Draft) => JSON.stringify(a) === JSON.stringify(b)
const sameScope = (a: Draft, b: Draft) => a.all === b.all && (a.all || JSON.stringify(a.entries) === JSON.stringify(b.entries))

type Asking = null | 'close' | 'remove'
type Failure = null | { kind: 'conflict' } | { kind: 'restricted'; drops: string[] } | { kind: 'other'; detail: string }

/**
 * GrantOverlay is one grant, added or edited (design connectors.md, Grant overlay): the source, who,
 * what they may read and the rules, with a note, all on one page so the whole grant is read before
 * Save. The dry run says what saving changes before it happens. Grants are saved as the source's
 * whole list at the version it was read, so two admins never overwrite each other; changing who on
 * an opened grant gives that same grant, by its id, to the new grantee, and its queries go with it.
 *
 * The list and its version are a snapshot taken when the source is chosen, not the live list the
 * page refetches: after another admin's save (409), Save again still sends the old version and is
 * refused again, and only Reload reads the grants afresh and replaces the snapshot and the draft.
 */
export default function GrantOverlay({
  sources,
  sourceName,
  fixed,
  open: opened,
  users,
  people,
  focusNote,
  onClose,
  onSaved,
  onReload,
  returnFocus,
}: {
  sources: ConnectorSource[]
  sourceName?: string
  /** fixed is set on a database's own page: the grant is for that database, so the source is text, not a choice. */
  fixed?: boolean
  open?: GrantRef
  users: AdminUser[]
  people: Map<string, AdminUser>
  focusNote?: boolean
  onClose: () => void
  onSaved: (s: Saved) => void
  onReload: () => Promise<ConnectorSource[] | undefined>
  returnFocus?: () => HTMLElement | null | undefined
}) {
  const ids = useId()
  const update = useUpdateSource()
  const [name, setName] = useState(sourceName ?? (sources.length === 1 ? sources[0].name : ''))
  const source = sources.find((s) => s.name === name)
  const snapOf = (list: ConnectorSource[], n: string) => {
    const s = list.find((x) => x.name === n)
    return s ? { grants: s.grants, version: s.grantsVersion } : null
  }
  const [snap, setSnap] = useState(() => snapOf(sources, name))
  const savedGrant = (r: GrantRef | null) => (r && snap ? snap.grants.find((g) => sameRef(g, r)) : undefined)

  // editing is the grant as saved that this window edits; null while adding.
  const [editing, setEditing] = useState<GrantRef | null>(opened ?? null)
  const [who, setWho] = useState<GrantRef | null>(opened ?? null)
  const [draft, setDraft] = useState<Draft>(() => {
    const g = opened && sources.find((s) => s.name === sourceName)?.grants.find((x) => sameRef(x, opened))
    return g ? draftOf(g) : fresh
  })
  const [changingWho, setChangingWho] = useState(false)
  const [switched, setSwitched] = useState('')
  const [asking, setAsking] = useState<Asking>(null)
  const [failure, setFailure] = useState<Failure>(null)
  const [missing, setMissing] = useState('')
  const [cleared, setCleared] = useState('')
  const [dry, setDry] = useState<{ key: string; state: 'asking' | 'done' | 'failed'; impact?: Impact }>({ key: '', state: 'asking' })
  const [removeDry, setRemoveDry] = useState<{ state: 'asking' | 'done' | 'failed'; impact?: Impact } | null>(null)

  const keepRef = useRef<HTMLButtonElement>(null)
  const cancelRemoveRef = useRef<HTMLButtonElement>(null)
  const whoRef = useRef<HTMLInputElement>(null)
  const noteRef = useRef<HTMLTextAreaElement>(null)
  const alertRef = useRef<HTMLDivElement>(null)
  const restrictedRef = useRef<HTMLDivElement>(null)
  const editOtherRef = useRef<HTMLButtonElement>(null)
  const changeRef = useRef<HTMLButtonElement>(null)
  // Where the focus goes once a pick has rendered: step 3's choice when adding, Change when editing.
  const focusNext = useRef<null | 'read' | 'change'>(null)

  const saved = savedGrant(editing)
  const savedDraft = saved ? draftOf(saved) : fresh
  // The policies the server offers, and the one this grant carries when it is not among them, so the
  // choice it has stays on screen.
  const offered = policyList(useInstance().data?.features)
  const policies = offered.some((p) => p.value === savedDraft.policy) ? offered : [...offered, policyUI(savedDraft.policy)]
  const isEdit = editing !== null
  const moving = isEdit && who !== null && !sameRef(who, editing)
  const clash = who !== null && !sameRef(who, editing ?? { kind: 'role' }) ? savedGrant(who) : undefined
  const changed = !isEdit || moving || !sameDraft(draft, savedDraft)
  const whoWords = who ? whoName(who) : ''
  const label = isEdit && editing ? grantName(editing, name) : ''

  // An API's grant names paths, a database's what is ticked in its catalog.
  const api = sourceKind(source ?? {}) === 'http'
  const list = useMemo(() => {
    if (!snap || !who) return null
    if (isEdit && editing) {
      // The same grant, by its id: who it is for may change, and its queries stay bound to it.
      const at = snap.grants.findIndex((x) => sameRef(x, editing))
      return snap.grants.map((x, i) => (i === at ? grantOf(who, draft, x.id, api) : x))
    }
    const g = grantOf(who, draft, undefined, api)
    return [...snap.grants, g]
  }, [snap, who, draft, isEdit, editing, api])
  // The served queries that run under the grant being edited, which go with it to a new grantee.
  const carried = (saved?.id && source?.usage?.grantQueries.find((q) => q.id === saved.id)?.queries) || 0
  const complete = !!list && !clash && (api ? pathsComplete({ all: draft.all, scope: draft.entries }) : draft.all || draft.entries.length > 0)
  const wantsDry = complete && (!isEdit || moving || !sameScope(draft, savedDraft))

  // The dry run, half a second after the last change of who or of what they may read; the rules and
  // the note alone change nothing a re-check sees. An answer counts only for the key it was asked for.
  const dryKey = wantsDry ? JSON.stringify({ who, all: draft.all, entries: draft.all ? [] : api ? pathsOf({ scope: draft.entries }) : draft.entries, version: snap?.version }) : ''
  useEffect(() => {
    if (!dryKey || !source || !list) return
    const ctl = new AbortController()
    const t = setTimeout(() => {
      grantsDryRun(source.id, { grants: list }, ctl.signal)
        .then((impact) => setDry({ key: dryKey, state: 'done', impact }))
        .catch((e: Error) => {
          if (e.name !== 'AbortError') setDry({ key: dryKey, state: 'failed' })
        })
    }, 500)
    return () => {
      clearTimeout(t)
      ctl.abort()
    }
    // dryKey stands for the list.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [dryKey, source?.id])

  useEffect(() => {
    if (asking === 'close') keepRef.current?.focus()
    if (asking === 'remove') cancelRemoveRef.current?.focus()
  }, [asking])
  useEffect(() => {
    if (failure?.kind === 'restricted') restrictedRef.current?.focus()
    else if (failure) alertRef.current?.focus()
  }, [failure])
  useEffect(() => {
    if (clash && isEdit) editOtherRef.current?.focus()
  }, [clash, isEdit])
  useEffect(() => {
    const next = focusNext.current
    if (!next || !who || changingWho) return
    focusNext.current = null
    if (next === 'change') changeRef.current?.focus()
    else document.querySelector<HTMLInputElement>(`input[name="${ids}-read"]:checked`)?.focus()
  }, [who, changingWho, editing, ids])

  // Waiting queries under this grant, for the note that switching to Open approves them.
  const waiting = useQueryApprovals({ source: source?.id, under: editing ? refKey(editing) : undefined, state: 'pending' }, !!(source && isEdit && policyUI(savedDraft.policy).holds))
  const waitingRows = waiting.data?.pages.flatMap((p) => p.items) ?? []
  const alone = waitingRows.filter((q) => q.boundTo.length === 1).length

  const requestClose = () => {
    if (asking) {
      setAsking(null)
      return
    }
    if (changed && (isEdit || who)) setAsking('close')
    else onClose()
  }

  function pickWho(r: GrantRef) {
    setChangingWho(false)
    setSwitched('')
    const existing = savedGrant(r)
    if (!isEdit && existing) {
      // Adding: someone who has a grant there already is edited, never given a second one.
      setEditing(r)
      setWho(r)
      setDraft(draftOf(existing))
      setSwitched(`${whoName(r)} already has a grant on ${name}, so you are editing it.`)
      focusNext.current = 'read'
      return
    }
    focusNext.current = isEdit ? 'change' : 'read'
    setWho(r)
  }

  function editOther(r: GrantRef) {
    const g = savedGrant(r)
    if (!g) return
    setEditing(r)
    setWho(r)
    setDraft(draftOf(g))
    setSwitched(`Editing the grant of ${grantName(r, name)}.`)
  }

  function chooseSource(n: string) {
    setName(n)
    setSnap(snapOf(sources, n))
    const next = sources.find((s) => s.name === n)
    if (!next) return
    if (who) {
      const g = next.grants.find((x) => sameRef(x, who))
      if (g) {
        setEditing(who)
        setDraft(draftOf(g))
        setSwitched(`${whoName(who)} already has a grant on ${n}, so you are editing it.`)
        return
      }
    }
    // What was chosen belongs to the source it was chosen on: a database's tables are nothing to an
    // API, nor its paths to a database. It goes with the source, also from behind Everything.
    if (draft.entries.length) {
      const nouns = sourceKind(next) === 'http' ? 'paths' : 'tables'
      if (!draft.all && who) setCleared(`What was ${api ? 'chosen' : 'ticked'} on ${name} was cleared: ${n} has its own ${nouns}.`)
      setDraft((d) => ({ ...d, entries: [] }))
    }
  }

  async function save() {
    setMissing('')
    setFailure(null)
    if (!source) return setMissing('Choose a source first.')
    if (!who) {
      whoRef.current?.focus()
      return setMissing('Choose who first.')
    }
    if (clash) return setMissing(`${whoName(who)} already has a grant on ${name}. Edit that grant, or choose someone else.`)
    if (api && !draft.all && pathsOf({ scope: draft.entries }).length === 0) return setMissing(`Add a path ${whoWords} may call first.`)
    if (api && !pathsComplete({ all: draft.all, scope: draft.entries })) {
      document.querySelector<HTMLElement>(`[id^="${ids}-read-path-"][aria-invalid="true"]`)?.focus()
      return setMissing('Fix the paths first.')
    }
    if (!draft.all && draft.entries.length === 0) return setMissing(`Choose what ${whoWords} may read first.`)
    if (noteLength(draft.note) > NOTE_MAX) {
      noteRef.current?.focus()
      return setMissing('Shorten the note to 500 characters first.')
    }
    try {
      const r = await update.mutateAsync({ id: source.id, body: { grants: list ?? [], grantsVersion: snap?.version ?? 0 } })
      onSaved(savedNotice(r.impact, r.recheckError))
    } catch (e) {
      failed(e as Error)
    }
  }

  function failed(e: Error) {
    if (e instanceof ApiError && e.status === 409 && e.problem.title === 'Grants changed') setFailure({ kind: 'conflict' })
    else if (e instanceof ApiError && e.status === 409 && e.problem.title === 'Used by public drops') {
      setDraft((d) => ({ ...d, visibility: 'any' }))
      setFailure({ kind: 'restricted', drops: e.problem.drops ?? [] })
    } else setFailure({ kind: 'other', detail: detailOf(e) })
  }

  function savedNotice(impact: Impact | null, recheckError?: string): Saved {
    const target = who!
    let lead: string
    if (moving && editing) {
      lead = `Moved the grant on ${name} from ${whoName(editing)} to ${whoName(target)}`
      lead += carried === 0 ? '.' : carried === 1 ? ', with the query that runs under it.' : `, with the ${plural(carried, 'query', 'queries')} that run under it.`
    } else if (!isEdit) lead = `Added a grant for ${whoName(target)} on ${name}.`
    else lead = `Saved the grant of ${grantName(target, name)}.`
    return { notice: lead, source: name, sourceId: source?.id ?? '', ring: target, impact, recheckError, noBlocks: isEdit && !moving }
  }

  async function startRemove() {
    if (!source || !editing || !snap) return
    setAsking('remove')
    setRemoveDry({ state: 'asking' })
    try {
      const impact = await grantsDryRun(source.id, { grants: snap.grants.filter((g) => !sameRef(g, editing)) })
      setRemoveDry({ state: 'done', impact })
    } catch {
      setRemoveDry({ state: 'failed' })
    }
  }

  async function doRemove() {
    if (!source || !editing || !snap) return
    try {
      const r = await update.mutateAsync({ id: source.id, body: { grants: snap.grants.filter((g) => !sameRef(g, editing)), grantsVersion: snap.version } })
      onSaved({ notice: `Removed the grant of ${grantName(editing, name)}.`, source: name, sourceId: source.id, impact: r.impact, recheckError: r.recheckError })
    } catch (e) {
      setAsking(null)
      failed(e as Error)
    }
  }

  /** reload reads the grants afresh, and puts the grant as now saved in place of the edits. */
  async function reload() {
    const fresh = await onReload()
    const next = fresh ? snapOf(fresh, name) : null
    setFailure(null)
    setSnap(next)
    const now = (r: GrantRef | null) => (r && next ? next.grants.find((g) => sameRef(g, r)) : undefined)
    const g = now(editing)
    if (g) {
      setWho(editing)
      setDraft(draftOf(g))
    } else if (who && now(who)) {
      setEditing(who)
      setDraft(draftOf(now(who)!))
      setSwitched(`${whoName(who)} already has a grant on ${name}, so you are editing it.`)
    }
  }

  const dryLine = (): ReactNode => {
    if (!wantsDry && !moving) return null
    if (dry.key !== dryKey || dry.state === 'asking') return wantsDry ? <p className="text-xs text-text-muted">Working out what saving changes…</p> : null
    if (moving && editing && who) {
      const lead =
        carried === 0
          ? `Saving moves the grant of ${whoName(editing)} to ${whoName(who)}. No queries run under it.`
          : carried === 1
            ? `Saving moves the grant of ${whoName(editing)} to ${whoName(who)}, with the query that runs under it.`
            : `Saving moves the grant of ${whoName(editing)} to ${whoName(who)}, with the ${plural(carried, 'query', 'queries')} that run under it.`
      if (dry.state === 'failed') return <p className="text-xs text-text-muted">{`${lead} Could not work out what else saving changes. Saving re-checks every query on ${name} all the same.`}</p>
      const b = dry.impact?.blocked ?? 0
      if (b > 0) {
        return (
          <Note tone="warning">
            <p>{`${lead} Saving blocks ${b} of them: what is set below no longer covers ${api ? (b === 1 ? 'the call it makes' : 'the calls they make') : `the tables ${b === 1 ? 'it reads' : 'they read'}`}.`}</p>
          </Note>
        )
      }
      return <p className="text-xs text-text-muted">{lead}</p>
    }
    if (dry.state === 'failed') return <p className="text-xs text-text-muted">{`Could not work out what saving changes. Saving re-checks every query on ${name} all the same.`}</p>
    const l = dryRunLine(dry.impact!, name)
    return l.warning ? (
      <Note tone="warning">
        <p>{l.text}</p>
      </Note>
    ) : (
      <p className="text-xs text-text-muted">{l.text}</p>
    )
  }

  const foot = (
    <div className="space-y-2">
      <div role="status">{dryLine()}</div>
      {missing && <FieldError id={`${ids}-missing`}>{missing}</FieldError>}
      {failure?.kind === 'conflict' && (
        <div ref={alertRef} tabIndex={-1} role="alert" className="outline-none">
          <Note tone="danger">
            <p>Another admin changed this source's grants since you read them. Reload them and save again.</p>
            <Button size="sm" variant="secondary" onClick={() => void reload()}>
              Reload
            </Button>
          </Note>
        </div>
      )}
      {failure?.kind === 'other' && (
        <div ref={alertRef} tabIndex={-1} role="alert" className="outline-none">
          <Note tone="danger">
            <p>{failure.detail}</p>
          </Note>
        </div>
      )}
      {asking === 'close' ? (
        <div className="flex flex-wrap items-center justify-end gap-2">
          <p className="mr-auto text-label">Close without saving? Your changes to this grant are lost.</p>
          <Button variant="secondary" onClick={onClose}>
            Close without saving
          </Button>
          <Button ref={keepRef} onClick={() => setAsking(null)}>
            Keep editing
          </Button>
        </div>
      ) : asking === 'remove' && editing ? (
        <div className="space-y-2">
          <div role="status">
            {removeDry?.state === 'asking' && <p className="text-xs text-text-muted">Removing the grant of {grantName(editing, name)}…</p>}
            {removeDry?.state === 'failed' && <p className="text-xs text-text-muted">Could not work out what removing changes. Removing re-checks every query on {name} all the same.</p>}
            {removeDry?.state === 'done' &&
              (() => {
                const l = dryRunLine(removeDry.impact!, name, 'Removing')
                return l.warning ? (
                  <Note tone="warning">
                    <p>{l.text}</p>
                  </Note>
                ) : (
                  <p className="text-xs text-text-muted">{l.text}</p>
                )
              })()}
          </div>
          <div className="flex justify-end gap-2">
            <Button ref={cancelRemoveRef} variant="secondary" onClick={() => setAsking(null)}>
              Cancel
            </Button>
            <Button variant="danger" loading={update.isPending} onClick={() => void doRemove()}>
              Remove grant
            </Button>
          </div>
        </div>
      ) : (
        <div className="flex flex-wrap items-center gap-2 max-[640px]:flex-col-reverse max-[640px]:items-stretch">
          {isEdit && (
            <Button variant="danger" onClick={() => void startRemove()}>
              <Trash2 aria-hidden="true" />
              Remove grant…
            </Button>
          )}
          <div className="ml-auto flex gap-2 max-[640px]:ml-0 max-[640px]:flex-col-reverse">
            <Button variant="secondary" disabled={update.isPending} onClick={requestClose}>
              Cancel
            </Button>
            <Button loading={update.isPending} disabled={isEdit && !changed} onClick={() => void save()}>
              {isEdit ? 'Save' : 'Add grant'}
            </Button>
          </div>
        </div>
      )}
    </div>
  )

  const picked = who && !changingWho
  const lines = who ? granteeLines(who, people) : null
  const stepLabel = (n: string, t: string) => (
    <p className="text-label font-medium">
      {n}. {t}
    </p>
  )
  const waitWho = <p className="text-label text-faint">Choose who first.</p>

  if (opened && editing && sameRef(editing, opened) && !saved && !moving) {
    return (
      <Overlay title="Edit grant" subtitle={grantName(opened, name)} onRequestClose={onClose} returnFocus={returnFocus}>
        <div className="space-y-3">
          <p className="text-sm">That grant is no longer on {name}.</p>
          <Button variant="secondary" onClick={onClose}>
            Close
          </Button>
        </div>
      </Overlay>
    )
  }

  return (
    <Overlay
      returnFocus={returnFocus}
      title={isEdit ? 'Edit grant' : 'Add grant'}
      subtitle={isEdit ? label : undefined}
      onRequestClose={requestClose}
      onOpenAutoFocus={(e) => {
        if (focusNote) {
          e.preventDefault()
          noteRef.current?.focus()
        } else if (!isEdit && name) {
          e.preventDefault()
          whoRef.current?.focus()
        }
      }}
      footer={foot}
    >
      <div className="space-y-6">
        <section className="grid gap-1.5">
          <label htmlFor={`${ids}-source`} className="text-label font-medium">
            1. Source
          </label>
          {isEdit || fixed ? (
            <p className="text-label">
              <span className="font-mono">{name}</span>
              <span className="text-text-muted"> · {driverName(source?.driver ?? '')}</span>
            </p>
          ) : (
            <Select id={`${ids}-source`} className="w-full" value={name} onChange={(e) => chooseSource(e.target.value)}>
              <option value="">Choose a source</option>
              {sources.map((s) => (
                <option key={s.id} value={s.name}>
                  {`${s.name} · ${driverName(s.driver)}`}
                </option>
              ))}
            </Select>
          )}
        </section>

        <section className="space-y-2">
          <p id={`${ids}-who`} className="text-label font-medium">
            2. Who
          </p>
          {picked && lines ? (
            <div className="flex items-center gap-2.5 rounded-card bg-sunken px-3 py-2 shadow-[inset_0_0_0_1px_var(--line)]">
              <GranteePicture r={who} people={people} />
              <span className="min-w-0 flex-1">
                <span className="block truncate text-label font-medium">{lines.name}</span>
                <span className="block truncate text-xs text-text-muted">{lines.line2}</span>
              </span>
              <Button ref={changeRef} size="sm" variant="ghost" onClick={() => setChangingWho(true)}>
                Change
              </Button>
            </div>
          ) : (
            <div className="flex items-center gap-2">
              <div className="flex-1">
                <WhoPicker
                  labelId={`${ids}-who`}
                  inputRef={whoRef}
                  disabled={!source}
                  users={users}
                  people={people}
                  taken={source?.grants ?? []}
                  current={changingWho && editing ? editing : undefined}
                  onPick={pickWho}
                  onEscape={() => setChangingWho(false)}
                />
              </div>
              {changingWho && (
                <Button size="sm" variant="ghost" onClick={() => setChangingWho(false)}>
                  Cancel
                </Button>
              )}
            </div>
          )}
          {!source && <p className="text-xs text-text-muted">Choose a source first.</p>}
          {switched && (
            <p role="status" className="text-xs">
              {switched}
            </p>
          )}
          {moving && editing && who && !clash && (
            <p role="status" className="text-xs">
              Was <strong>{whoName(editing)}</strong>. Saving moves the grant to {whoName(who)}, with what is set below and the queries that run under it.{' '}
              <Button size="sm" variant="ghost" aria-label={`Keep ${whoName(editing)}`} onClick={() => setWho(editing)}>
                Undo
              </Button>
            </p>
          )}
          {clash && isEdit && who && (
            <Note tone="warning">
              <p>
                {whoName(who)} already has a grant on {name}. Each grantee has one grant on a source, so the two are not merged.
                {!sameDraft(draft, savedDraft) && ' Editing that grant drops your changes to this one.'}
              </p>
              <div className="flex gap-2">
                <Button ref={editOtherRef} size="sm" variant="secondary" onClick={() => editOther(who)}>
                  Edit the grant of {whoName(who)}
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setWho(editing)}>
                  Undo
                </Button>
              </div>
            </Note>
          )}
          <p className="text-xs text-text-muted">A grant names one grantee. To give several people the same access, add a grant for each person.</p>
          <Slot name="grant.picker.notice" />
        </section>

        <section className="space-y-2">
          {stepLabel('3', `What ${who ? (moving && editing ? whoName(editing) : whoWords) : 'they'} may ${api ? 'call' : 'read'}`)}
          {!who ? (
            waitWho
          ) : api ? (
            <>
              <PathsStep
                name={`${ids}-read`}
                value={{ all: draft.all, scope: draft.entries }}
                onChange={(v) => {
                  setCleared('')
                  setDraft((d) => ({ ...d, all: v.all, entries: v.scope }))
                }}
              />
              {cleared && <p className="text-xs text-warning">{cleared}</p>}
            </>
          ) : (
            <ReadStep
              name={`${ids}-read`}
              label={`Scope of ${moving && editing ? whoName(editing) : whoWords} on ${name}`}
              source={source}
              draft={draft}
              saved={isEdit ? savedDraft.entries : undefined}
              cleared={cleared}
              onDraft={(d) => {
                setCleared('')
                setDraft(d)
              }}
            />
          )}
        </section>

        <section className="space-y-3">
          {stepLabel('4', 'Rules')}
          {!who ? (
            waitWho
          ) : (
            <>
              {policies.length > 1 && (
                <Radios
                  legend="Policy, how their queries are approved"
                  name={`${ids}-policy`}
                  value={draft.policy}
                  onChange={(v) => setDraft((d) => ({ ...d, policy: v }))}
                  options={policies.map((p) => ({ value: p.value, title: p.title, help: p.help }))}
                />
              )}
              {isEdit && policyUI(savedDraft.policy).holds && !policyUI(draft.policy).holds && alone > 0 && (
                <p role="status" className="text-xs text-text-muted">
                  {`Saving approves ${plural(alone, 'waiting query', 'waiting queries')} that ${alone === 1 ? 'runs' : 'run'} under this grant alone.`}
                  {waitingRows.length > alone && ' A query that also runs under another grant that holds it keeps waiting.'}
                </p>
              )}
              {isEdit && !policyUI(savedDraft.policy).holds && policyUI(draft.policy).holds && <p className="text-xs text-text-muted">Queries already approved stay approved.</p>}
              <Radios
                legend="Drops, which drops may use it"
                name={`${ids}-visibility`}
                value={draft.visibility}
                onChange={(v) => setDraft((d) => ({ ...d, visibility: v as Draft['visibility'] }))}
                options={[
                  { value: 'any', title: 'Any drop', help: 'Organization, restricted and private drops.' },
                  { value: 'restricted', title: 'Restricted and private drops only', help: "For data not everyone at the organization may see. Organization drops can't deploy queries under this grant." },
                ]}
              />
              {failure?.kind === 'restricted' && (
                <div ref={restrictedRef} tabIndex={-1} role="alert" className="outline-none">
                  <Note tone="danger">
                    <p>Queries in the published versions of these drops run under this grant, and everyone may see them. Make those drops restricted or private first, or deploy those queries under another grant.</p>
                    <ul className="list-disc pl-5">
                      {failure.drops.slice(0, 8).map((d) => (
                        <li key={d} className="font-mono text-xs">
                          {d}
                        </li>
                      ))}
                    </ul>
                    {failure.drops.length > 8 && <p>and {failure.drops.length - 8} more</p>}
                  </Note>
                </div>
              )}
            </>
          )}
        </section>

        <section>
          {!who ? (
            <div className="grid gap-1.5">
              <p className="text-label font-medium">Note</p>
              {waitWho}
            </div>
          ) : (
            <NoteField inputRef={noteRef} value={draft.note} onChange={(v) => setDraft((d) => ({ ...d, note: v }))} hint="Why this grant is here. Only admins see it." />
          )}
        </section>
      </div>
    </Overlay>
  )
}

function ReadStep({ name, label, source, draft, saved, cleared, onDraft }: { name: string; label: string; source?: ConnectorSource; draft: Draft; saved?: ScopeEntry[]; cleared: string; onDraft: (d: Draft) => void }) {
  const catalog = useCatalog(source?.id)
  const refresh = useTestFields()
  const schemas = new Set((catalog.data ?? []).map((r) => `${r.database ?? ''}|${r.schema}`)).size
  return (
    <div className="space-y-3">
      <Radios
        legend="What they may read"
        name={name}
        hideLegend
        value={draft.all ? 'all' : 'chosen'}
        onChange={(v) => onDraft({ ...draft, all: v === 'all' })}
        options={[
          { value: 'all', title: 'Everything', help: 'Every table and view the role can read, including ones added later.' },
          { value: 'chosen', title: 'Chosen schemas and tables', help: 'Only what is ticked below.' },
        ]}
      />
      {!draft.all && (
        <>
          {catalog.isPending && (
            <p role="status" className="text-label text-text-muted">
              Reading what this role can read…
            </p>
          )}
          {catalog.isError && (
            <div className="space-y-2 rounded-card bg-sunken px-3.5 py-3 text-label">
              <p>{source?.name} could not be read, so its tables can't be listed.</p>
              <p className="font-mono text-xs">{detailOf(catalog.error)}</p>
              <Button size="sm" variant="secondary" onClick={() => void catalog.refetch()}>
                Try again
              </Button>
            </div>
          )}
          {catalog.data && <ScopeTree label={label} catalog={catalog.data} entries={draft.entries} saved={saved} onChange={(entries) => onDraft({ ...draft, entries })} />}
          {catalog.data && (
            <p className="flex items-center gap-2 text-xs text-text-muted">
              {`${plural(catalog.data.length, 'table and view', 'tables and views')}, in ${plural(schemas, 'schema')}.`}
              <Button size="sm" variant="ghost" loading={refresh.isPending} onClick={() => source && refresh.mutate({ source: source.id, body: {} })}>
                Refresh
              </Button>
            </p>
          )}
          {cleared && <p className="text-xs text-warning">{cleared}</p>}
        </>
      )}
    </div>
  )
}
