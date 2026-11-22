import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router'
import { detailOf } from '../../api/client'
import { useConnect, useConnections, useDisconnect } from '../../api/connections'
import type { Connection } from '../../api/types'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import Dialog from '../ui/Dialog'
import { Input } from '../ui/Input'
import { signInWord } from '../../lib/connectors'
import { day } from './day'
import { Row, Rows, SectionHead, Tile, emptyRow } from './rows'

/** localPath keeps only an address on this dashboard: where a sign-in may come back to. */
// A browser drops tabs and newlines from an address and reads a backslash as a slash, so any of
// them can turn a path into another site's address: none is allowed.
// eslint-disable-next-line no-control-regex
const localPath = (p: string | null) => (p && p.startsWith('/') && !p.startsWith('//') && !/[\u0000- \\]/.test(p) ? p : undefined)

// One dot and word per state (design-system.html, Status: .dotword): green when connected, amber when
// the server signed the member out and wants them back, an empty ring when never connected. The
// button says what to do about it (Sign in again, Connect), so the word says the state.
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

/**
 * Servers is the member's own connections to the MCP servers an admin has connected, the first list
 * of the Connections page. A drop's query that calls a server's tool runs with a member's own
 * connection, so the server decides what each member sees: connecting is signing in to it once, here.
 *
 * A server that signs in with OAuth sends the browser to its own page and back; one that takes a
 * token asks for it in a dialog. ?connect=<source> starts that for one source (the viewer's Data item
 * and the command line link here), ?returnTo=<path> is where to land afterwards, and ?error= and
 * ?connected= are what a sign-in came back with. The error is the server's own text: it is shown as
 * text and nothing else. A connection that needs its sign-in again comes first.
 */
export default function Servers() {
  const list = useConnections()
  const connect = useConnect()
  const disconnect = useDisconnect()
  const [params, setParams] = useSearchParams()
  const [tokenFor, setTokenFor] = useState<Connection | null>(null)
  const [token, setToken] = useState('')
  const [failure, setFailure] = useState('')
  const started = useRef(false)
  const id = useId()
  const returnTo = localPath(params.get('returnTo'))
  const came = params.get('error') ?? ''
  const connected = params.get('connected') ?? ''
  const rows = list.data ? [...list.data.filter((c) => c.state === 'needs_reauth'), ...list.data.filter((c) => c.state !== 'needs_reauth')] : []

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

  // ?connect=<source> starts the connection once the list names the source.
  const wanted = params.get('connect')
  useEffect(() => {
    if (!wanted || started.current || !list.data) return
    const c = list.data.find((x) => x.source === wanted)
    if (!c || c.state === 'connected') return
    started.current = true
    start(c)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [wanted, list.data])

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

  return (
    <section aria-labelledby={id}>
      <SectionHead id={id} title="MCP servers" count={rows.length} line="Drops read these with your sign-in." />
      <p role="status" className="mb-3 text-label empty:hidden">
        {connected ? `Connected to ${connected}.` : ''}
      </p>
      <p role="alert" className="mb-3 text-label text-danger empty:hidden">
        {failure || came}
      </p>
      {list.isPending && (
        <p role="status" className="text-label text-text-muted">
          Loading connections
        </p>
      )}
      {list.isError && (
        <p role="alert" className="text-label text-danger">
          The connections could not be loaded. {detailOf(list.error)}
        </p>
      )}
      {list.data && rows.length === 0 && <p className={emptyRow}>No MCP servers yet. An admin adds them.</p>}
      {rows.length > 0 && (
        <Rows labelledBy={id} first="Server" second="Sign-in" last="Status">
          {rows.map((c) => (
            <Row
              key={c.source}
              data-connection={c.source}
              label={c.source}
              mono
              tile={<Tile>{c.source.charAt(0).toUpperCase()}</Tile>}
              line2={<span className="truncate font-mono">{c.url}</span>}
              second={signInWord(c.auth)}
              secondNarrow={null}
              ends={<Status c={c} />}
            >
              {c.state === 'connected' ? (
                <Button variant="secondary" size="sm" onClick={() => disconnect.mutate(c.source)} loading={disconnect.isPending && disconnect.variables === c.source}>
                  Disconnect
                </Button>
              ) : (
                <Button variant={c.state === 'needs_reauth' ? 'primary' : 'secondary'} size="sm" onClick={() => start(c)} loading={connect.isPending && connect.variables?.source === c.source}>
                  {c.state === 'needs_reauth' ? 'Sign in again' : 'Connect'}
                </Button>
              )}
            </Row>
          ))}
        </Rows>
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
