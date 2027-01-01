import { Braces, ChevronRight, Database, Globe, Plug } from 'lucide-react'
import { useEffect, useId, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useSearchParams } from 'react-router'
import { detailOf } from '../../api/client'
import { useConnect, useConnections, useDisconnect, useMemberSources, type MemberSource } from '../../api/connections'
import type { Connection, SourceGrant } from '../../api/types'
import { driverName, entryKey, scopeWords, uniqueEntries, signInWord, sourceKind, whoName } from '../../lib/connectors'
import { policyUI } from '../../lib/extend'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import Dialog from '../ui/Dialog'
import { Input } from '../ui/Input'
import Segmented from '../ui/Segmented'
import { day } from './day'
import { Row, Rows, Tile, emptyRow } from './rows'

/** localPath keeps only an address on this dashboard: where a sign-in may come back to. */
// A browser drops tabs and newlines from an address and reads a backslash as a slash, so any of
// them can turn a path into another site's address: none is allowed.
// eslint-disable-next-line no-control-regex
const localPath = (p: string | null) => (p && p.startsWith('/') && !p.startsWith('//') && !/[\u0000- \\]/.test(p) ? p : undefined)

// One dot and word per state (design-system.html, Status: .dotword): green when connected or when
// nothing is asked of the member, amber when the server signed the member out and wants them back,
// an empty ring when never connected. The button says what to do about it, so the word says the state.
const dotword = "inline-flex items-center gap-[7px] text-label font-medium whitespace-nowrap before:size-[7px] before:shrink-0 before:rounded-full before:content-['']"

function Status({ c }: { c: Connection }) {
  const mark =
    c.state === 'connected'
      ? { cls: 'text-success before:bg-current', text: c.connectedAt ? `Connected ${day(c.connectedAt)}` : 'Connected' }
      : c.state === 'needs_reauth'
        ? { cls: 'text-warning before:bg-current', text: 'Signed out' }
        : { cls: 'text-text-muted before:shadow-[inset_0_0_0_1.5px_currentColor]', text: 'Not connected' }
  return (
    <span className={cn(dotword, mark.cls)} data-state={c.state || 'none'}>
      {mark.text}
    </span>
  )
}

function Ready() {
  return (
    <span className={cn(dotword, 'text-success before:bg-current')} data-state="ready">
      Ready
    </span>
  )
}

/**
 * Item is one source as the list shows it. A database reads with its own login under the member's
 * grant, and an API is called with its own credential under one; an MCP server either signs each
 * person in (sign-in) or asks nobody to (open). conn is the member's own connection to a server that
 * signs them in.
 */
type Item = { name: string; kind: 'db' | 'api' | 'signin' | 'open'; src: MemberSource; conn: Connection }

function itemOf(src: MemberSource, conns: Connection[] | undefined): Item {
  const kind = src.kind === 'http' ? 'api' : src.kind !== 'mcp' ? 'db' : src.auth === 'none' ? 'open' : 'signin'
  // When the connections could not be read, the source's own connected flag still says the state.
  const conn = conns?.find((c) => c.source === src.name) ?? { source: src.name, url: '', auth: src.auth ?? 'oauth', state: src.connected && kind === 'signin' ? 'connected' : '' }
  return { name: src.name, kind, src, conn }
}

/** granted is a source that takes grants: a database or an API. */
const granted = (it: Item) => it.kind === 'db' || it.kind === 'api'

const needsYou = (it: Item) => it.kind === 'signin' && it.conn.state === 'needs_reauth'

/** line2 tells a source apart under its name: a database's engine, or the address of an API or a server. */
function line2(it: Item): string {
  if (it.kind === 'db') return `${driverName(it.src.driver)} database`
  if (it.kind === 'api') return it.src.baseUrl || 'HTTP API'
  return it.conn.url || 'MCP server'
}

/** access is the Access column: how a drop reads the source, then the detail under it. */
function access(it: Item): [string, string] {
  if (it.kind === 'signin') return ['Your own sign-in', signInWord(it.conn.auth)]
  if (it.kind === 'open') return ['No sign-in', 'Same for everyone']
  const grants = it.src.grants ?? []
  // An admin reads every source whole, named by a grant or not: their scope is everything while no
  // grant of theirs is.
  const kind = it.kind === 'api' ? 'http' : undefined
  // Two grants that name the same thing name it once.
  const scope = { all: it.src.scope.all, scope: uniqueEntries(it.src.scope.scope) }
  // On an API everything is every GET, also for an admin: a POST is a path some grant names.
  if (grants.length === 0 || (it.src.scope.all && !grants.some((g) => g.all))) return ['As an admin', it.kind === 'api' ? scopeWords(scope, kind) : 'Everything']
  const rule = grants.length === 1 ? policyUI(grants[0].policy).title : ''
  return ['Granted by an admin', [scopeWords(scope, kind), rule].filter(Boolean).join(' · ')]
}

const how: Record<Item['kind'], string> = {
  signin: 'Everyone who opens a drop calls it with their own sign-in, so the server decides what each person sees.',
  db: 'Your drops read it with a read-only login an admin set up. Everyone who opens a drop sees the same rows.',
  api: 'Your drops call it the way an admin set it up. Nobody who opens a drop signs in to it.',
  open: 'Nobody signs in. Everyone who opens a drop gets the same answers.',
}

const chip = 'inline-flex h-[22px] items-center rounded-sm bg-sunken px-2 font-mono text-xs'
const part = 'grid gap-1.5'
const partHead = 'text-xs font-medium text-faint'

function Part({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className={part}>
      <h3 className={partHead}>{title}</h3>
      {children}
    </section>
  )
}

// A grant by email names the member themself; any other kind is named as the admin pages name it.
const grantee = (g: SourceGrant) => (g.kind === 'email' ? 'You' : whoName(g))
const reach = (g: SourceGrant) => (g.visibility === 'restricted' ? 'Restricted and private drops only' : 'Any drop')

/**
 * Details is a source opened, in the app's one dialog: how the member's drops read it, then what
 * they may read (a database's scope and the grants that name them, or a server's tools), then their
 * own sign-in where the server asks for one. Only grants that name the member reach the page.
 */
function Details({ it, onConnect, onDisconnect, onClose }: { it: Item; onConnect: () => void; onDisconnect: () => void; onClose: () => void }) {
  const tools = it.src.tools ?? []
  const icon = it.kind === 'db' ? <Database /> : it.kind === 'api' ? <Braces /> : it.kind === 'open' ? <Globe /> : <Plug />
  const paths = uniqueEntries(it.src.scope.scope).filter((e) => e.path)
  const action =
    it.kind !== 'signin' ? null : it.conn.state === 'connected' ? (
      <Button variant="secondary" onClick={onDisconnect}>
        Disconnect
      </Button>
    ) : (
      <Button onClick={onConnect}>{it.conn.state === 'needs_reauth' ? 'Sign in again' : 'Connect'}</Button>
    )
  return (
    <Dialog
      open
      onOpenChange={(o) => !o && onClose()}
      title={it.name}
      description={line2(it)}
      icon={icon}
      footer={
        <>
          {/* Close in every source's dialog, with or without an action beside it, so one never says Done
              and another Close for the same thing. */}
          <Button variant="secondary" onClick={onClose}>
            Close
          </Button>
          {action}
        </>
      }
    >
      <div className="grid gap-4">
        <Part title={it.kind === 'api' ? 'How your drops call it' : 'How your drops read it'}>
          <p className="text-label">{how[it.kind]}</p>
        </Part>
        {it.kind === 'api' ? (
          <>
            <Part title="What you may call">
              {it.src.scope.all && <p className="text-label">Every path with GET</p>}
              {paths.length > 0 && (
                <ul className="flex flex-wrap gap-1" aria-label="What you may call">
                  {paths.map((e) => (
                    // A path can be long: its chip grows and breaks where a table's name would not.
                    <li key={entryKey(e)} className={cn(chip, 'h-auto min-h-[22px] max-w-full py-0.5 break-all')}>
                      {entryKey(e)}
                    </li>
                  ))}
                </ul>
              )}
              {!it.src.scope.all && paths.length === 0 && <p className="text-label">Nothing yet</p>}
            </Part>
            <Part title={(it.src.grants ?? []).length > 1 ? 'Your grants' : 'Your grant'}>
              {(it.src.grants ?? []).length === 0 ? (
                <p className="text-label">No grant names you. As an admin you may call every path with GET.</p>
              ) : (
                <ul className="grid gap-1.5">
                  {(it.src.grants ?? []).map((g) => (
                    <li key={`${g.kind}:${g.value}`} className="grid grid-cols-[110px_minmax(0,1fr)] gap-x-3 text-label">
                      <span className="text-text-muted">{grantee(g)}</span>
                      <span>
                        {scopeWords(g, 'http')} · {policyUI(g.policy).title} · {reach(g)}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </Part>
            {(it.src.note || it.src.docs) && (
              <Part title="From the admin">
                {it.src.note && <p className="text-label break-words whitespace-pre-wrap">{it.src.note}</p>}
                {it.src.docs && (
                  <a href={it.src.docs} target="_blank" rel="noreferrer" className="justify-self-start text-label break-all text-accent-text underline-offset-2 hover:underline focus-ring">
                    {it.src.docs}
                  </a>
                )}
              </Part>
            )}
          </>
        ) : it.kind === 'db' ? (
          <>
            <Part title="What you may read">
              {it.src.scope.all ? (
                <p className="text-label">Everything its login can read</p>
              ) : (
                <ul className="flex flex-wrap gap-1" aria-label="What you may read">
                  {uniqueEntries(it.src.scope.scope).map((e) => (
                    <li key={entryKey(e)} className={chip}>
                      {entryKey(e)}
                    </li>
                  ))}
                </ul>
              )}
            </Part>
            <Part title={(it.src.grants ?? []).length > 1 ? 'Your grants' : 'Your grant'}>
              {(it.src.grants ?? []).length === 0 ? (
                <p className="text-label">No grant names you. As an admin you read everything.</p>
              ) : (
                <ul className="grid gap-1.5">
                  {(it.src.grants ?? []).map((g) => (
                    <li key={`${g.kind}:${g.value}`} className="grid grid-cols-[110px_minmax(0,1fr)] gap-x-3 text-label">
                      <span className="text-text-muted">{grantee(g)}</span>
                      <span>
                        {scopeWords(g)} · {policyUI(g.policy).title} · {reach(g)}
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </Part>
          </>
        ) : (
          <Part title="Tools your drops may call">
            {it.src.allow === 'listed' ? (
              tools.length ? (
                <ul className="flex flex-wrap gap-1" aria-label="Tools your drops may call">
                  {tools.map((t) => (
                    <li key={t} className={chip}>
                      {t}
                    </li>
                  ))}
                </ul>
              ) : (
                <p className="text-label">None yet</p>
              )
            ) : (
              <p className="text-label">{it.src.allow === 'all' ? 'Every tool, including ones that change data' : 'Every tool that says it only reads'}</p>
            )}
          </Part>
        )}
        {it.kind === 'signin' && (
          <Part title="Your sign-in">
            <dl className="grid grid-cols-[110px_minmax(0,1fr)] gap-x-3 gap-y-1.5 text-label">
              <dt className="text-text-muted">State</dt>
              <dd>
                <Status c={it.conn} />
              </dd>
              <dt className="text-text-muted">Signs in with</dt>
              <dd>{signInWord(it.conn.auth)}</dd>
            </dl>
          </Part>
        )}
      </div>
    </Dialog>
  )
}

type Filter = 'all' | 'needs' | 'db' | 'mcp' | 'api'

/**
 * Sources is the Data sources tab of Connections: every source an admin connected that the member may
 * use in a drop, in one list. A database reads with its own login under the member's grant and a server
 * with no sign-in answers everyone alike, so neither asks for anything; only an MCP server that signs
 * each person in has an action here, because a drop's call to it runs with the member's own connection.
 * A row opens its details in a dialog.
 *
 * A server that signs in with OAuth sends the browser to its own page and back; one that takes a
 * token asks for it in a dialog. ?connect=<source> starts that for one source (the viewer's Data item
 * and the command line link here), ?returnTo=<path> is where to land afterwards, and ?error= and
 * ?connected= are what a sign-in came back with. The error is the server's own text: it is shown as
 * text and nothing else. A connection that needs its sign-in again comes first.
 */
export default function Sources() {
  const sources = useMemberSources()
  const list = useConnections()
  const connect = useConnect()
  const disconnect = useDisconnect()
  const [params, setParams] = useSearchParams()
  const [tokenFor, setTokenFor] = useState<Connection | null>(null)
  const [token, setToken] = useState('')
  const [failure, setFailure] = useState('')
  const [filter, setFilter] = useState<Filter>('all')
  const [open, setOpen] = useState<string | null>(null)
  const started = useRef(false)
  const id = useId()
  const returnTo = localPath(params.get('returnTo'))
  const came = params.get('error') ?? ''
  const connected = params.get('connected') ?? ''

  // A kind this version does not know is left out, as the server leaves out one it does not have:
  // nothing here could say how a drop reads it.
  const items = (sources.data ?? [])
    .filter((s) => sourceKind(s) !== 'other')
    .map((s) => itemOf(s, list.data)).sort((a, b) => Number(needsYou(b)) - Number(needsYou(a)) || a.name.localeCompare(b.name))
  const counts: Record<Filter, number> = {
    all: items.length,
    needs: items.filter(needsYou).length,
    db: items.filter((it) => it.kind === 'db').length,
    mcp: items.filter((it) => !granted(it)).length,
    api: items.filter((it) => it.kind === 'api').length,
  }
  // A choice is offered only when it would show something, and All only beside another choice.
  const labels: Record<Filter, string> = { all: 'All', needs: 'Needs you', db: 'Databases', mcp: 'MCP servers', api: 'APIs' }
  const offered = (['all', 'needs', 'db', 'mcp', 'api'] as const).filter((f) => f === 'all' || (counts[f] > 0 && counts[f] < items.length) || (f === 'needs' && counts.needs > 0))
  const shown: Filter = offered.includes(filter) ? filter : 'all'
  const rows = items.filter((it) => shown === 'all' || (shown === 'needs' ? needsYou(it) : shown === 'db' ? it.kind === 'db' : shown === 'api' ? it.kind === 'api' : !granted(it)))
  const opened = open ? items.find((it) => it.name === open) : undefined
  const ready = !!sources.data && !list.isPending

  function start(c: Connection) {
    setFailure('')
    if (c.auth === 'token') {
      setToken('')
      setTokenFor(c)
      return
    }
    connect.mutate(
      { source: c.source, returnTo },
      {
        onSuccess: (r) => {
          if (r?.authorizeUrl) window.location.assign(r.authorizeUrl)
        },
        onError: (e) => setFailure(detailOf(e)),
      },
    )
  }

  // ?connect=<source> starts the connection once the list names the source, and leaves the address,
  // so coming back to the tab does not start it again. Should the connections not load, the sources
  // still name a server that signs the member in.
  const wanted = params.get('connect')
  useEffect(() => {
    if (!wanted || started.current) return
    const c = list.data ? list.data.find((x) => x.source === wanted) : list.isError && sources.data ? items.find((it) => it.name === wanted && it.kind === 'signin')?.conn : undefined
    if (!c && !list.isError && !list.data) return
    started.current = true
    setParams(
      (p) => {
        p.delete('connect')
        return p
      },
      { replace: true },
    )
    if (c && c.state !== 'connected') start(c)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wanted, list.data, list.isError, sources.data])

  // A filter that no longer shows anything goes back to All, rather than coming back on its own later.
  useEffect(() => {
    if (!offered.includes(filter)) setFilter('all')
  }, [offered, filter])

  function sendToken(e: FormEvent) {
    e.preventDefault()
    if (!tokenFor) return
    connect.mutate(
      { source: tokenFor.source, token: token.trim() },
      {
        onSuccess: () => {
          setTokenFor(null)
          setToken('')
          connect.reset()
          if (returnTo) window.location.assign(returnTo)
          else setParams({ connected: tokenFor.source })
        },
        onError: (err) => setFailure(detailOf(err)),
      },
    )
  }

  function actionOf(it: Item) {
    if (it.kind !== 'signin') return <ChevronRight aria-hidden="true" className="ml-auto size-4 text-faint" />
    const c = it.conn
    // Each button sits above the name's overlay, so clicking it does not open the details.
    return c.state === 'connected' ? (
      <Button variant="secondary" size="sm" className="relative z-[1]" onClick={() => disconnect.mutate(c.source)} loading={disconnect.isPending && disconnect.variables === c.source}>
        Disconnect
      </Button>
    ) : (
      <Button variant={c.state === 'needs_reauth' ? 'primary' : 'secondary'} size="sm" className="relative z-[1]" onClick={() => start(c)} loading={connect.isPending && connect.variables?.source === c.source}>
        {c.state === 'needs_reauth' ? 'Sign in again' : 'Connect'}
      </Button>
    )
  }

  return (
    <section aria-labelledby={id}>
      <h2 id={id} className="sr-only">
        Data sources
      </h2>
      {ready && offered.length > 1 && (
        <Segmented
          label="Show"
          value={shown}
          onChange={(v) => setFilter(v as Filter)}
          options={offered.map((f) => ({ value: f, label: labels[f], count: counts[f] }))}
          className="mb-2 max-w-full overflow-x-auto [&>button]:shrink-0"
        />
      )}
      <p className="mb-3 text-xs text-text-muted">Every source an admin connected that you may use in a drop. Only MCP servers that sign you in ask for anything.</p>
      <p role="status" className="mb-3 text-label empty:hidden">
        {connected ? `Connected to ${connected}.` : ''}
      </p>
      <p role="alert" className="mb-3 text-label text-danger empty:hidden">
        {failure || came}
      </p>
      {/* The list waits for both answers, so a server's state never shows wrong and then jumps. */}
      {(sources.isPending || list.isPending) && !sources.isError && (
        <p role="status" className="text-label text-text-muted">
          Loading data sources
        </p>
      )}
      {list.isError && (
        <p role="alert" className="mb-3 text-label text-danger">
          Your sign-ins could not be loaded, so a server's state may be out of date. {detailOf(list.error)}
        </p>
      )}
      {sources.isError && (
        <p role="alert" className="text-label text-danger">
          The data sources could not be loaded. {detailOf(sources.error)}
        </p>
      )}
      {ready && items.length === 0 && <p className={emptyRow}>No data sources yet. An admin connects them.</p>}
      {ready && rows.length > 0 && (
        <Rows labelledBy={id} first="Source" second="Access" last="State">
          {rows.map((it) => {
            const [word, detail] = access(it)
            return (
              <Row
                key={it.name}
                data-source={it.name}
                label={it.name}
                mono
                onOpen={() => setOpen(it.name)}
                tile={<Tile>{it.kind === 'db' ? <Database /> : it.kind === 'api' ? <Braces /> : it.name.charAt(0).toUpperCase()}</Tile>}
                line2={<span className={cn('truncate', ((it.kind === 'api' && it.src.baseUrl) || (!granted(it) && it.conn.url)) && 'font-mono')}>{line2(it)}</span>}
                second={
                  <span className="grid">
                    <span className="truncate text-label text-text">{word}</span>
                    <span className="truncate">{detail}</span>
                  </span>
                }
                secondNarrow={word}
                ends={it.kind === 'signin' ? <Status c={it.conn} /> : <Ready />}
              >
                {actionOf(it)}
              </Row>
            )
          })}
        </Rows>
      )}

      {opened && (
        <Details
          it={opened}
          onClose={() => setOpen(null)}
          onConnect={() => {
            setOpen(null)
            start(opened.conn)
          }}
          onDisconnect={() => {
            setOpen(null)
            disconnect.mutate(opened.name)
          }}
        />
      )}

      <Dialog
        open={tokenFor !== null}
        onOpenChange={(o) => {
          if (o) return
          // The token is not kept once the dialog has gone.
          setTokenFor(null)
          setToken('')
          connect.reset()
        }}
        title={tokenFor ? `Connect to ${tokenFor.source}` : 'Connect'}
        description="Paste a token for this server. It is stored sealed and never shown again."
        footer={
          <>
            <Button variant="secondary" onClick={() => setTokenFor(null)}>
              Cancel
            </Button>
            <Button type="submit" form="connect-token" loading={connect.isPending} disabled={token.trim() === ''}>
              Connect
            </Button>
          </>
        }
      >
        <form id="connect-token" onSubmit={sendToken} className="space-y-2">
          <label className="block text-label font-medium" htmlFor="connect-token-input">
            Token
          </label>
          <Input id="connect-token-input" type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} className="w-full" />
          <p role="alert" className="text-label text-danger empty:hidden">
            {failure}
          </p>
        </form>
      </Dialog>
    </section>
  )
}
