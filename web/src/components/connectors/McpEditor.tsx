import { useEffect, useState, type FormEvent } from 'react'
import { ApiError, detailOf } from '../../api/client'
import { useSourceTools } from '../../api/connections'
import { useUpdateSource } from '../../api/connectors'
import type { ConnectorSource, ConnectorSourceInput } from '../../api/types'
import { mcpConfigOf, type McpConfig } from '../../lib/connectors'
import { Slot } from '../Slot'
import Button from '../ui/Button'
import { buttonClass } from '../ui/buttonClass'
import { cn } from '../ui/cn'
import Checkbox from '../ui/Checkbox'
import { Input, Select } from '../ui/Input'
import { Note } from './bits'
import { Field } from './McpAddPanel'

/** radio is a native radio in v2's teal, with the focus ring. */
const radio = 'size-4 shrink-0 accent-[var(--accent)] focus-ring'

/**
 * McpEditor is an MCP server's Tools and Connection tabs. It stays mounted while the source's page
 * is open, whichever tab shows, so a choice made on one tab is kept while the admin looks at another,
 * and one Save saves both.
 *
 * An MCP server signs each member in itself, so the source holds no credential and takes no grants.
 * Its tools are read with the admin's own connection. A tool that does not say it only reads cannot
 * be chosen; one that says nothing about itself can, and the admin who chooses it is vouching that it
 * only reads.
 *
 * Pointing the source at another server, or changing how members sign in, forgets every member's
 * connection and the tools: a token given for one server must never be sent to another.
 */
export default function McpEditor({ source, tab, onSaved }: { source: ConnectorSource; tab: string; onSaved: (note?: string) => void }) {
  const update = useUpdateSource()
  const saved = mcpConfigOf(source)
  const [url, setUrl] = useState(saved.url ?? '')
  const [auth, setAuth] = useState(saved.auth ?? 'oauth')
  const [clientId, setClientId] = useState(saved.oauthClientId ?? '')
  const [issuer, setIssuer] = useState(saved.oauthIssuer ?? '')
  const [secret, setSecret] = useState('')
  const [drops, setDrops] = useState(saved.drops ?? 'any')
  const [access, setAccess] = useState(saved.access ?? 'own')
  const [tools, setTools] = useState<string[]>(saved.tools ?? [])
  // Which tools drops may call: every one that says it only reads, the ones ticked here, or all.
  // ?tools=choose is how the page comes back from connecting with the choice the admin had made.
  const [allow, setAllow] = useState(new URLSearchParams(window.location.search).get('tools') === 'choose' ? 'listed' : (saved.allow ?? ((saved.tools ?? []).length > 0 ? 'listed' : 'readonly')))
  const listed = allow === 'listed'
  // Read once: left in the address, it would choose again on a later visit.
  useEffect(() => {
    const u = new URL(window.location.href)
    if (u.searchParams.has('tools')) {
      u.searchParams.delete('tools')
      window.history.replaceState(window.history.state, '', u.pathname + u.search)
    }
  }, [])
  const [failure, setFailure] = useState('')
  const offered = useSourceTools(source.id, listed)
  const notConnected = offered.error instanceof ApiError && offered.error.problem.status === 409
  // Another server, or another way to sign in to it: connections and tools do not carry over.
  const moved = url.trim() !== (saved.url ?? '') || auth !== (saved.auth ?? '') || issuer.trim() !== (saved.oauthIssuer ?? '') || clientId.trim() !== (saved.oauthClientId ?? '')

  function body(): ConnectorSourceInput {
    const config: McpConfig = { url: url.trim(), auth, allow, tools: moved || !listed ? [] : tools, drops, access }
    if (saved.policy) config.policy = saved.policy
    if (auth === 'oauth' && clientId.trim()) config.oauthClientId = clientId.trim()
    if (auth === 'oauth' && issuer.trim()) config.oauthIssuer = issuer.trim()
    const out = { name: source.name, driver: 'mcp', config } as unknown as ConnectorSourceInput
    if (secret.trim()) (out as { secret?: string }).secret = secret.trim()
    return out
  }

  function save(e: FormEvent) {
    e.preventDefault()
    setFailure('')
    // The page says it was saved, and what members now have to do.
    const note = moved ? (auth === 'none' ? 'Members no longer connect to it.' : listed ? 'Every member connects again, and you choose its tools again.' : 'Every member connects again.') : undefined
    update.mutate({ id: source.id, body: body() }, { onSuccess: () => onSaved(note), onError: (err) => setFailure(detailOf(err)) })
  }

  const toggle = (t: string, on: boolean) => setTools(on ? [...tools.filter((x) => x !== t), t].sort() : tools.filter((x) => x !== t))
  const here = `${window.location.pathname}?tools=choose`

  if (tab !== 'tools' && tab !== 'connection') return null
  return (
    <form onSubmit={save} className="max-w-2xl space-y-4">
      {tab === 'tools' && (
        <>
          <fieldset className="space-y-3">
            <legend className="sr-only">Which tools drops may call</legend>
            <div className="flex items-center gap-2.5 text-label">
              <input id="mcp-allow-readonly" type="radio" name="mcp-allow" className={radio} checked={allow === 'readonly'} onChange={() => setAllow('readonly')} />
              <label htmlFor="mcp-allow-readonly" className="font-medium">
                Read-only tools
              </label>
            </div>
            <div className="flex items-center gap-2.5 text-label">
              <input id="mcp-allow-listed" type="radio" name="mcp-allow" className={radio} checked={listed} onChange={() => setAllow('listed')} />
              <label htmlFor="mcp-allow-listed" className="font-medium">
                Chosen tools
              </label>
            </div>
            <div className="flex items-start gap-2.5 text-label">
              <input id="mcp-allow-all" type="radio" name="mcp-allow" className={cn(radio, 'mt-0.5')} checked={allow === 'all'} onChange={() => setAllow('all')} aria-describedby="mcp-allow-all-hint" />
              <div>
                <label htmlFor="mcp-allow-all" className="block font-medium">
                  All tools
                </label>
                <p id="mcp-allow-all-hint" className="text-xs text-warning">
                  Includes tools that write.
                </p>
              </div>
            </div>
          </fieldset>
          {listed && tools.length === 0 && <Note tone="warning">No tool is chosen, so drops can call nothing on {source.name}.</Note>}
          {listed && notConnected && (
            <div className="space-y-2">
              <p className="text-label">The list is read with your own connection.</p>
              <a className={buttonClass({ variant: 'secondary' })} href={`/connections?connect=${encodeURIComponent(source.name)}&returnTo=${encodeURIComponent(here)}`}>
                Connect and load tools
              </a>
            </div>
          )}
          {listed && offered.isPending && (
            <p role="status" className="text-label text-text-muted">
              Loading tools
            </p>
          )}
          {listed && offered.isError && !notConnected && <Note tone="danger">The tools could not be read. {detailOf(offered.error)}</Note>}
          {listed && offered.data && (
            <ul aria-label="Tools" className="overflow-hidden rounded-card shadow-[0_0_0_1px_var(--line)]">
              {offered.data.map((t) => (
                <li key={t.name} data-tool={t.name} className="space-y-0.5 border-t border-line px-3.5 py-2.5 first:border-t-0 hover:bg-hover">
                  <Checkbox label={t.name} className="font-mono text-label" checked={tools.includes(t.name)} disabled={(t.writes && !tools.includes(t.name)) || moved} onCheckedChange={(on) => toggle(t.name, on === true)} />
                  <p className="pl-6 text-xs text-text-muted">{t.description}</p>
                  {t.writes && <p className="pl-6 text-xs text-text-muted">Does not say it only reads, so a drop may not call it.</p>}
                  {!t.writes && !t.readOnly && <p className="pl-6 text-xs text-warning">Says nothing about what it changes.</p>}
                </li>
              ))}
            </ul>
          )}
        </>
      )}

      {tab === 'connection' && (
        <>
          <Field id="mcp-url" label="Address">
            <Input id="mcp-url" className="w-full" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://mcp.example.com/mcp" required />
          </Field>
          {url.trim().startsWith('http://') && <Note tone="warning">This address has no TLS. Members' tokens are sent to it as they are.</Note>}
          <Field id="mcp-auth" label="How members sign in">
            <Select id="mcp-auth" className="w-full" value={auth} onChange={(e) => setAuth(e.target.value)}>
              <option value="oauth">OAuth: each member signs in on the server's own page</option>
              <option value="token">Token: each member pastes a token</option>
              <option value="none">None: the server asks nobody to sign in</option>
            </Select>
          </Field>
          {auth === 'oauth' && (
            <div className="space-y-4 rounded-card bg-sunken p-4">
              <Field id="mcp-client-id" label="Client id" hint="Leave empty for a server that registers its clients itself.">
                <Input id="mcp-client-id" className="w-full" value={clientId} onChange={(e) => setClientId(e.target.value)} />
              </Field>
              <Field id="mcp-issuer" label="Sign-in server" hint="Needed with a client id.">
                <Input id="mcp-issuer" className="w-full" value={issuer} onChange={(e) => setIssuer(e.target.value)} placeholder="https://login.example.com" />
              </Field>
              <Field id="mcp-secret" label="Client secret" hint="Stored sealed and sent to the sign-in server alone.">
                <Input id="mcp-secret" className="w-full" type="password" autoComplete="off" value={secret} onChange={(e) => setSecret(e.target.value)} placeholder={source.secret ? 'Set. Type to replace it.' : ''} />
              </Field>
            </div>
          )}
          {moved && <Note tone="warning">Saving this forgets every member's connection to {source.name} and its tools.</Note>}
          <Field id="mcp-drops" label="Which drops may use it">
            <Select id="mcp-drops" className="w-full" value={drops} onChange={(e) => setDrops(e.target.value)}>
              <option value="any">Any drop</option>
              <option value="restricted">Restricted and private drops only</option>
            </Select>
          </Field>
          <Slot name="source.mcp.rules" access={access} onAccess={setAccess} />
        </>
      )}

      <p role="alert" className="text-label text-danger empty:hidden">
        {failure}
      </p>
      <div className="flex justify-end border-t border-line pt-4">
        <Button type="submit" loading={update.isPending}>
          Save
        </Button>
      </div>
    </form>
  )
}
