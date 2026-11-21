import { Plug } from 'lucide-react'
import { useEffect, useId, useRef, useState, type FormEvent } from 'react'
import { useSearchParams } from 'react-router'
import { detailOf } from '../../api/client'
import { useConnect, useConnections, useDisconnect } from '../../api/connections'
import type { Connection } from '../../api/types'
import Button from '../ui/Button'
import Dialog from '../ui/Dialog'
import { Input } from '../ui/Input'
import { signInWord } from '../../lib/connectors'
import { day } from './day'
import { Row, Rows, SectionHead } from './rows'

/** localPath keeps only an address on this dashboard: where a sign-in may come back to. */
// A browser drops tabs and newlines from an address and reads a backslash as a slash, so any of
// them can turn a path into another site's address: none is allowed.
// eslint-disable-next-line no-control-regex
const localPath = (p: string | null) => (p && p.startsWith('/') && !p.startsWith('//') && !/[\u0000- \\]/.test(p) ? p : undefined)

// One mark per state, as ExpiryMark has: the icon differs with the colour, and so do the words.
function Status({ c }: { c: Connection }) {
  const mark =
    c.state === 'connected'
      ? { icon: '●', cls: 'text-success', text: c.connectedAt ? `Connected ${day(c.connectedAt)}` : 'Connected' }
      : c.state === 'needs_reauth'
        ? { icon: '▲', cls: 'text-warning', text: 'Sign in again' }
        : { icon: '○', cls: 'text-muted-foreground', text: 'Not connected' }
  return (
    <span className={mark.cls} data-state={c.state || 'none'}>
      <span aria-hidden="true" className="mr-1">
        {mark.icon}
      </span>
      <span>{mark.text}</span>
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
    <section aria-labelledby={id} className="mt-6">
      <SectionHead id={id} title="MCP servers" count={rows.length} line="Drops read these with your sign-in." />
      <p role="status" className="mb-3 text-sm empty:hidden">
        {connected ? `Connected to ${connected}.` : ''}
      </p>
      <p role="alert" className="mb-3 text-sm text-danger empty:hidden">
        {failure || came}
      </p>
      {list.isPending && (
        <p role="status" className="text-sm text-muted-foreground">
          Loading connections
        </p>
      )}
      {list.isError && (
        <p role="alert" className="text-sm text-danger">
          The connections could not be loaded. {detailOf(list.error)}
        </p>
      )}
      {list.data && rows.length === 0 && <p className="rounded-card border bg-card p-4 text-sm text-muted-foreground">No MCP servers yet. An admin adds them.</p>}
      {rows.length > 0 && (
        <Rows labelledBy={id} first="Server" second="Sign-in" last="Status">
          {rows.map((c) => (
            <Row
              key={c.source}
              data-connection={c.source}
              label={c.source}
              mono
              line2={<span className="truncate">{c.url}</span>}
              second={signInWord(c.auth)}
              secondNarrow={null}
              ends={<Status c={c} />}
            >
              {c.state === 'connected' ? (
                <Button variant="outline" size="sm" onClick={() => disconnect.mutate(c.source)} loading={disconnect.isPending && disconnect.variables === c.source}>
                  Disconnect
                </Button>
              ) : (
                <Button size="sm" onClick={() => start(c)} loading={connect.isPending && connect.variables?.source === c.source}>
                  <Plug aria-hidden="true" />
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
            <Button variant="outline" onClick={() => setTokenFor(null)}>
              Cancel
            </Button>
            <Button type="submit" form="connect-token" loading={connect.isPending} disabled={token.trim() === ''}>
              Connect
            </Button>
          </>
        }
      >
        <form id="connect-token" onSubmit={sendToken} className="space-y-2">
          <label className="block text-sm font-medium" htmlFor="connect-token-input">
            Token
          </label>
          <Input id="connect-token-input" type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} />
          <p role="alert" className="text-sm text-danger empty:hidden">
            {failure}
          </p>
        </form>
      </Dialog>

    </section>
  )
}
