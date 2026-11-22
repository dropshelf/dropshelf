import { AlertCircle, Check, CircleAlert, Loader2, Minus, Server } from 'lucide-react'
import { useEffect, useState, type FormEvent, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { detailOf } from '../../api/client'
import { useProbeServer, type ServerProbe } from '../../api/connections'
import { useCreateSource } from '../../api/connectors'
import type { ConnectorSourceInput } from '../../api/types'
import { sourcePath } from '../../lib/connectors'
import Button from '../ui/Button'
import Dialog from '../ui/Dialog'
import { Input, Select } from '../ui/Input'

const STEPS: { id: ServerProbe['steps'][number]['id']; label: string }[] = [
  { id: 'connect', label: 'Connecting to the server' },
  { id: 'signin', label: 'Looking up sign-in settings' },
  { id: 'provider', label: 'Checking the sign-in provider' },
]

/** whole is the address once it is one a server could be asked at: a scheme and a host. */
function whole(url: string): string {
  const t = url.trim()
  if (!/^https?:\/\//i.test(t) || /\s/.test(t)) return ''
  let u: URL
  try {
    u = new URL(t)
  } catch {
    return ''
  }
  // A host with a dot, a port or a path after it is one somebody finished typing: "https://tickets"
  // may still become "https://tickets.example.com", "https://tickets/mcp" will not.
  const done = u.hostname.includes('.') || u.port !== '' || u.hostname === 'localhost' || /^https?:\/\/[^/?#]+\//i.test(t)
  return u.hostname !== '' && u.username === '' && done ? t : ''
}

/** useSettled is value once it has stopped changing for a moment, so a check is not sent per keystroke. */
function useSettled(value: string, ms = 500): string {
  const [settled, setSettled] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setSettled(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return settled
}

export function Field({ id, label, hint, children }: { id: string; label: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="grid gap-1.5">
      <label htmlFor={id} className="text-label font-medium">
        {label}
      </label>
      {children}
      {hint && (
        <p id={`${id}-hint`} className="text-xs text-text-muted">
          {hint}
        </p>
      )}
    </div>
  )
}

function StepIcon({ state }: { state: string }) {
  if (state === 'pending') return <Loader2 aria-hidden="true" className="size-4 animate-spin text-text-muted motion-reduce:animate-none" />
  if (state === 'ok') return <Check aria-hidden="true" className="size-4 text-success" />
  if (state === 'failed') return <CircleAlert aria-hidden="true" className="size-4 text-warning" />
  return <Minus aria-hidden="true" className="size-4 text-faint" />
}

/**
 * McpAddPanel adds an MCP server as a source by its name and address (design 2026-11-21, adding an
 * MCP server by name and address). The server is asked what it is: whether anything answers MCP
 * there, where it says members sign in, and whether that sign-in server registers clients. What
 * comes back decides what else is asked, which is usually nothing.
 *
 * The check says what the server says of itself. That members can really sign in is shown when the
 * first of them connects. Nothing is chosen here: the source takes every tool that says it only reads,
 * and its Tools tab is where an admin narrows that. A server that
 * describes itself badly can still be added: Continue anyway opens the fields the check would have
 * filled.
 */
export default function McpAddPanel() {
  const navigate = useNavigate()
  const create = useCreateSource()
  const [name, setName] = useState('')
  const [url, setUrl] = useState('')
  const [manual, setManual] = useState(false)
  const [auth, setAuth] = useState('oauth')
  const [clientId, setClientId] = useState('')
  const [issuer, setIssuer] = useState('')
  const [secret, setSecret] = useState('')
  const [failure, setFailure] = useState('')
  const address = whole(url)
  const asked = useSettled(address)
  const probe = useProbeServer(asked === address ? asked : '')
  const found = asked === address ? probe.data : undefined
  const checking = address !== '' && !found && !probe.isError
  const close = () => navigate('/admin/connectors')

  const stateOf = (id: string) =>
    found
      ? (found.steps.find((s) => s.id === id) ?? {
          state: 'skipped',
          detail: 'Skipped',
        })
      : { state: checking ? 'pending' : 'skipped', detail: '' }
  const unreachable = found?.steps[0]?.state === 'failed'
  const badProvider = !!found && !unreachable && found.auth === ''
  // What the check could not settle is settled by hand.
  const failedToAsk = probe.isError && !found
  const byHand = manual || failedToAsk
  const needsClient = !byHand && found?.auth === 'oauth' && !found.registersClients
  const usable = !!found && found.auth !== ''
  const ready = name.trim() !== '' && address !== '' && (byHand ? true : usable && (!needsClient || clientId.trim() !== ''))
  const callback = `${window.location.origin}/api/v1/connections/callback`

  /** retype takes a change to the address. Another address is another server: what was settled by hand, or typed for the old one, goes. */
  function retype(next: string) {
    if (whole(next) !== address) {
      setManual(false)
      setClientId('')
      setSecret('')
      setIssuer('')
    }
    setUrl(next)
  }

  function body(): ConnectorSourceInput {
    const config: Record<string, unknown> = {
      url: address,
      auth: byHand ? auth : (found?.auth ?? 'oauth'),
      allow: 'readonly',
      tools: [],
      drops: 'any',
    }
    // A client id is sent only while its field is on screen: one typed for another address is not.
    const asksClient = byHand || needsClient
    if (config.auth === 'oauth' && asksClient && clientId.trim()) {
      config.oauthClientId = clientId.trim()
      config.oauthIssuer = byHand ? issuer.trim() : (found?.issuer ?? '')
    }
    const out: Record<string, unknown> = {
      name: name.trim(),
      driver: 'mcp',
      config,
    }
    if (config.auth === 'oauth' && asksClient && secret.trim()) out.secret = secret.trim()
    return out as unknown as ConnectorSourceInput
  }

  function save(e: FormEvent) {
    e.preventDefault()
    if (!ready) return
    setFailure('')
    create.mutate(body(), {
      // The next step for a new server is which tools drops may call.
      onSuccess: (s) => navigate(sourcePath(s.name, 'tools')),
      onError: (err) => setFailure(detailOf(err)),
    })
  }

  const clientFields = (
    <>
      <Field
        id="mcp-client-id"
        label="Client id"
        hint={
          <>
            Register dropshelf at the sign-in server with this redirect address: <code className="break-all font-mono">{callback}</code>
          </>
        }
      >
        <Input id="mcp-client-id" value={clientId} onChange={(e) => setClientId(e.target.value)} aria-describedby="mcp-client-id-hint" autoComplete="off" className="w-full" />
      </Field>
      <Field id="mcp-secret" label="Client secret" hint="Only if the client has one. It is stored sealed and sent to the sign-in server alone.">
        <Input id="mcp-secret" type="password" value={secret} onChange={(e) => setSecret(e.target.value)} aria-describedby="mcp-secret-hint" autoComplete="off" className="w-full" />
      </Field>
    </>
  )

  return (
    <Dialog
      open
      onOpenChange={(o) => !o && close()}
      icon={<Server aria-hidden="true" />}
      title="Add MCP server"
      description="Connect a server your company runs. Each member signs in to it themselves, so the server decides what each of them sees."
      size="lg"
      footer={
        <>
          <Button variant="secondary" onClick={close}>
            Cancel
          </Button>
          {(unreachable || badProvider) && !byHand ? (
            // Its own key: a button that became the submit button under the pointer would submit
            // the form with the same click.
            <Button key="continue" type="button" onClick={() => setManual(true)}>
              Continue anyway
            </Button>
          ) : (
            <Button key="add" type="submit" form="mcp-add" disabled={!ready} loading={create.isPending}>
              Add source
            </Button>
          )}
        </>
      }
    >
      <form id="mcp-add" onSubmit={save} className="space-y-5">
        <Field id="mcp-name" label="Name" hint="Shown in the sources list, and what a drop's queries call it.">
          <Input id="mcp-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="tickets" aria-describedby="mcp-name-hint" autoComplete="off" required className="w-full" />
        </Field>
        <Field id="mcp-url" label="Address" hint="The HTTPS address where the server accepts MCP requests, for example https://mcp.example.com/mcp.">
          <Input id="mcp-url" value={url} onChange={(e) => retype(e.target.value)} placeholder="https://mcp.example.com/mcp" aria-describedby="mcp-url-hint" autoComplete="off" inputMode="url" required className="w-full" />
        </Field>

        {url.trim() !== '' && address === '' && (
          <p className="-mt-3 text-xs text-text-muted" role="status">
            {/^https?:\/\//i.test(url.trim()) ? 'Finish the address to check the server.' : 'Start the address with https://'}
          </p>
        )}
        {address.toLowerCase().startsWith('http://') && (
          <p className="-mt-3 text-xs text-warning">This address has no TLS. Members' tokens are sent to it as they are, and the instance must allow such addresses.</p>
        )}
        {address !== '' && !manual && (
          <section aria-labelledby="mcp-check" className="space-y-1">
            <h3 id="mcp-check" className="text-label font-medium text-text-muted" role="status">
              {checking ? 'Checking the server…' : failedToAsk ? 'The server could not be checked' : 'Server check'}
            </h3>
            {!failedToAsk && (
              <ul aria-label="Server check" className="overflow-hidden rounded-card shadow-[0_0_0_1px_var(--line)]">
                {STEPS.map((s) => {
                  const st = stateOf(s.id)
                  return (
                    <li key={s.id} data-step={s.id} data-state={st.state} className="flex items-start gap-3 border-t border-line px-3.5 py-2.5 first:border-t-0">
                      <span className="mt-0.5 flex size-5 shrink-0 items-center justify-center">
                        <StepIcon state={st.state} />
                      </span>
                      <span className="min-w-0">
                        <span className="block text-label">{s.label}</span>
                        <span className="block text-xs text-text-muted empty:hidden">{st.detail}</span>
                      </span>
                    </li>
                  )
                })}
              </ul>
            )}
          </section>
        )}

        {(unreachable || badProvider || failedToAsk) && !manual && (
          <div role="alert" className="flex gap-2.5 rounded-card bg-danger-soft px-3.5 py-2.5">
            <AlertCircle aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-danger" />
            <div className="space-y-1 text-label">
              <p>
                {failedToAsk ? `The check did not run: ${detailOf(probe.error)}` : unreachable ? 'No MCP server answered at this address. Check it for typos before continuing.' : "The server's sign-in could not be used as it describes it."}
              </p>
              <p className="text-text-muted">{byHand ? 'Fill in how members sign in below.' : 'Select Continue anyway to set the source up by hand.'}</p>
            </div>
          </div>
        )}

        {needsClient && clientFields}

        {byHand && (
          <>
            {manual && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-card bg-sunken px-3.5 py-2.5 text-label">
                <p>You are setting this source up by hand, because the check could not settle it.</p>
                <Button type="button" variant="secondary" size="sm" onClick={() => setManual(false)}>
                  Check the server again
                </Button>
              </div>
            )}
            <Field id="mcp-auth" label="How members sign in">
              <Select id="mcp-auth" value={auth} onChange={(e) => setAuth(e.target.value)} className="w-full">
                <option value="oauth">OAuth: each member signs in on the server's own page</option>
                <option value="token">Token: each member pastes a token</option>
                <option value="none">None: the server asks nobody to sign in</option>
              </Select>
            </Field>
            {auth === 'oauth' && (
              <>
                <Field id="mcp-issuer" label="Sign-in server" hint="Needed with a client id. Leave both empty for a server that registers its clients itself.">
                  <Input id="mcp-issuer" value={issuer} onChange={(e) => setIssuer(e.target.value)} placeholder="https://login.example.com" aria-describedby="mcp-issuer-hint" autoComplete="off" className="w-full" />
                </Field>
                {clientFields}
              </>
            )}
          </>
        )}

        {usable && !byHand && (
          <div className="space-y-1 rounded-card bg-sunken px-3.5 py-2.5 text-label">
            <p>
              {found?.auth === 'none'
                ? 'Nobody signs in to this server: drops call it as it is, and every visitor sees the same.'
                : found?.auth === 'token'
                  ? 'Each member connects with a token the server issued them.'
                  : "Each member signs in on the server's own page."}
            </p>
            {found?.tools && found.tools.offered > 0 && found.tools.readOnly === 0 ? (
              <p className="text-warning">
                None of its {found.tools.offered} tools says that it only reads, so drops can call none of them yet. After adding it, choose its tools.
              </p>
            ) : (
              <p className="text-text-muted">
                Drops may call every tool that says it only reads{found?.tools && found.tools.offered > 0 ? ` (${found.tools.readOnly} of its ${found.tools.offered})` : ''}.
              </p>
            )}
          </div>
        )}
        {failure && (
          <p role="alert" className="text-label text-danger">
            {failure}
          </p>
        )}
      </form>
    </Dialog>
  )
}
