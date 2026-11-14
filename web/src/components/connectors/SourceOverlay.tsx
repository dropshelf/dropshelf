import { Check, Trash2, Users } from 'lucide-react'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { Link, useLocation, useNavigate } from 'react-router'
import { ApiError, detailOf } from '../../api/client'
import { useCreateSource, useDeleteSource, useQueryApprovals, useRecheck, useSources, useTestFields, useUpdateSource } from '../../api/connectors'
import type { ConnectorSource, ConnectorSourceInput, ConnectorTest } from '../../api/types'
import { configOf, driverName, listWords, plural, pointsTo, seconds, sortGrants, splitDuration, whoName, type Unit } from '../../lib/connectors'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import { Input, Select, Textarea } from '../ui/Input'
import Overlay from '../ui/Overlay'
import { FieldError, Note } from './bits'
import { impactSentence } from './impact'

const NAME = /^[a-z0-9][a-z0-9_-]{0,63}$/
const MB = 2 ** 20

type Driver = 'postgres' | 'snowflake'
type Fields = Record<string, string>
type Limits = { cacheDefault: { n: number; unit: Unit }; cacheMin: { n: number; unit: Unit }; rows: string; mb: string; timeout: string; conns: string }

const driverFields: Record<Driver, { key: string; label: string; hint?: string; required: boolean; wide?: boolean }[]> = {
  postgres: [
    { key: 'host', label: 'Host', required: true },
    { key: 'port', label: 'Port', required: false },
    { key: 'database', label: 'Database', required: true },
    { key: 'user', label: 'User', required: true },
  ],
  snowflake: [
    { key: 'account', label: 'Account', hint: 'The account identifier, like myorg-myaccount.', required: true },
    { key: 'user', label: 'User', required: true },
    { key: 'role', label: 'Role', required: true },
    { key: 'warehouse', label: 'Warehouse', required: true },
    { key: 'database', label: 'Database', hint: "Used for names without a database. A grant's scope can cover every database the role reads.", required: true },
  ],
}

const secretLabel = (d: Driver) => (d === 'snowflake' ? 'Private key' : 'Password')

function fieldsOf(s: ConnectorSource | null): Fields {
  if (!s) return { port: '5432', sslmode: 'verify-full' }
  const out: Fields = {}
  for (const [k, v] of Object.entries(configOf(s))) if (v !== undefined && v !== null) out[k] = String(v)
  return out
}

function limitsOf(s: ConnectorSource | null): Limits {
  if (!s) return { cacheDefault: { n: 15, unit: 'm' }, cacheMin: { n: 1, unit: 'm' }, rows: '10000', mb: '5', timeout: '30', conns: '4' }
  return {
    cacheDefault: splitDuration(s.cacheDefault),
    cacheMin: splitDuration(s.cacheMin),
    rows: String(s.maxRows),
    mb: String(Math.round((s.maxBytes / MB) * 10) / 10),
    timeout: String(seconds(splitDuration(s.timeout))),
    conns: String(s.maxConcurrent),
  }
}

/** configBody is the driver's fields as the server takes them: a port is a number, an empty field is left out. */
function configBody(driver: Driver, f: Fields): ConnectorSourceInput['config'] {
  const keys = driver === 'postgres' ? ['host', 'port', 'database', 'user', 'sslmode', 'rootCert'] : ['account', 'user', 'role', 'warehouse', 'database']
  const out: Record<string, string | number> = {}
  for (const k of keys) {
    const v = (f[k] ?? '').trim()
    if (v === '') continue
    out[k] = k === 'port' ? Number(v) : v
  }
  return out as unknown as ConnectorSourceInput['config']
}

/**
 * SourceOverlay is one source, added (name null) or edited, in the overlay (design connectors.md,
 * Source overlay): Connection, Limits and, once added, Grants, with one Save in the foot. It waits for
 * the sources list to name the source, so opened by its address it says it is loading, and a source
 * deleted meanwhile says so.
 */
export default function SourceOverlay({ name }: { name: string | null }) {
  const sources = useSources()
  const navigate = useNavigate()
  const close = () => navigate('/admin/connectors')
  if (name === null) return <SourceForm source={null} />
  const source = sources.data?.find((s) => s.name === name)
  if (source) return <SourceForm key={source.id} source={source} />
  return (
    // Its window gives way to the source's own once the list names it: nothing to give the focus back to.
    <Overlay title={name} titleClassName="font-mono" onRequestClose={close} onCloseAutoFocus={(e) => e.preventDefault()}>
      {sources.isPending ? (
        <div className="space-y-2">
          <p role="status" className="sr-only">
            Loading the source
          </p>
          {[0, 1, 2].map((i) => (
            <div key={i} aria-hidden="true" className="h-4 rounded-sm bg-muted" />
          ))}
        </div>
      ) : (
        <div className="space-y-3">
          <p>That source is no longer here.</p>
          <Button variant="outline" onClick={close}>
            Close
          </Button>
        </div>
      )}
    </Overlay>
  )
}

type Asking = null | 'close' | 'delete'

function SourceForm({ source }: { source: ConnectorSource | null }) {
  const navigate = useNavigate()
  const sources = useSources()
  const location = useLocation()
  const added = (location.state as { added?: string } | null)?.added
  const create = useCreateSource()
  const update = useUpdateSource()
  const remove = useDeleteSource()
  const test = useTestFields()
  const isNew = source === null

  const [driver, setDriver] = useState<Driver>((source?.driver as Driver) ?? 'postgres')
  const [name, setName] = useState(source?.name ?? '')
  const [fields, setFields] = useState<Fields>(() => fieldsOf(source))
  const [secretMode, setSecretMode] = useState<'value' | 'env'>('value')
  const [secret, setSecret] = useState(isNew ? '' : '')
  const [replacing, setReplacing] = useState(isNew)
  const [limits, setLimits] = useState<Limits>(() => limitsOf(source))
  // initial is what is saved: after a Save the saved values are the new baseline.
  const [initial, setInitial] = useState(() => ({ fields: fieldsOf(source), limits: limitsOf(source) }))
  const [status, setStatus] = useState(added ? `${added} was added.` : '')
  const [missing, setMissing] = useState('')
  const [nameError, setNameError] = useState('')
  const [failure, setFailure] = useState('')
  const [asking, setAsking] = useState<Asking>(null)
  const [result, setResult] = useState<ConnectorTest | null>(null)
  const [testMissing, setTestMissing] = useState('')
  const nameRef = useRef<HTMLInputElement>(null)
  // leaving is set when Add source hands the window over to the new source's own, which takes the focus.
  const leaving = useRef(false)
  // nextAfterDelete is the row the focus goes to once this source is deleted; refocusDelete brings
  // the focus back to Delete source… when its question is put away.
  const nextAfterDelete = useRef<string | null>(null)
  const refocusDelete = useRef(false)
  const titleRef = useRef<HTMLHeadingElement>(null)
  const addGrantRef = useRef<HTMLButtonElement>(null)
  const keepRef = useRef<HTMLButtonElement>(null)
  const cancelDeleteRef = useRef<HTMLButtonElement>(null)
  const deleteRef = useRef<HTMLButtonElement>(null)
  const failureRef = useRef<HTMLDivElement>(null)
  const fieldRefs = useRef<Record<string, HTMLInputElement | HTMLTextAreaElement | null>>({})
  const ids = useId()

  const connChanged = isNew || JSON.stringify(fields) !== JSON.stringify(initial.fields) || (replacing && secret !== '')
  const limitsChanged = JSON.stringify(limits) !== JSON.stringify(initial.limits)
  const dirty = isNew ? name !== '' || secret !== '' || JSON.stringify(fields) !== JSON.stringify(initial.fields) || limitsChanged : connChanged || limitsChanged
  const changedSections = [!isNew && connChanged && 'Connection', limitsChanged && 'Limits'].filter(Boolean) as string[]
  const label = source?.name ?? name

  useEffect(() => {
    if (asking === 'close') keepRef.current?.focus()
    if (asking === 'delete') cancelDeleteRef.current?.focus()
    if (asking === null && refocusDelete.current) {
      refocusDelete.current = false
      deleteRef.current?.focus()
    }
  }, [asking])
  useEffect(() => {
    if (failure) failureRef.current?.focus()
  }, [failure])
  useEffect(() => {
    if (status !== 'Saved') return
    const t = setTimeout(() => setStatus(''), 4000)
    return () => clearTimeout(t)
  }, [status])

  const close = (deleted?: string) => navigate('/admin/connectors', deleted ? { state: { deleted } } : undefined)
  const requestClose = () => {
    if (asking) {
      refocusDelete.current = asking === 'delete'
      setAsking(null)
      return
    }
    if (dirty) setAsking('close')
    else close()
  }

  /** missingFields names what a new source still needs, and the first such field. */
  function missingFields(): { words: string[]; first?: string } {
    const words: string[] = []
    let first: string | undefined
    for (const f of driverFields[driver]) {
      if (f.required && !(fields[f.key] ?? '').trim()) {
        words.push(`${f.key === 'account' ? 'an' : 'a'} ${f.label.toLowerCase()}`)
        first ??= f.key
      }
    }
    if (isNew && !secret.trim()) {
      words.push(driver === 'snowflake' ? 'a private key' : 'a password')
      first ??= 'secret'
    }
    return { words, first }
  }

  const limitsBody = (): ConnectorSourceInput => {
    const out: ConnectorSourceInput = {}
    const i = initial.limits
    if (isNew || JSON.stringify(limits.cacheDefault) !== JSON.stringify(i.cacheDefault)) out.cacheDefault = `${limits.cacheDefault.n}${limits.cacheDefault.unit}`
    if (isNew || JSON.stringify(limits.cacheMin) !== JSON.stringify(i.cacheMin)) out.cacheMin = `${limits.cacheMin.n}${limits.cacheMin.unit}`
    if (limits.rows !== i.rows || isNew) out.maxRows = Number(limits.rows)
    if (limits.mb !== i.mb || isNew) out.maxBytes = Math.round(Number(limits.mb) * MB)
    if (limits.timeout !== i.timeout || isNew) out.timeout = `${Number(limits.timeout)}s`
    if (limits.conns !== i.conns || isNew) out.maxConcurrent = Number(limits.conns)
    return out
  }

  async function save() {
    setMissing('')
    setFailure('')
    setNameError('')
    if (isNew) {
      if (!NAME.test(name)) {
        setNameError(name ? 'Use lowercase letters, digits, - and _, starting with a letter or digit.' : 'Name the source first.')
        nameRef.current?.focus()
        return
      }
      const m = missingFields()
      if (m.words.length) {
        setMissing(`Add ${listWords(m.words)} first.`)
        fieldRefs.current[m.first ?? '']?.focus()
        return
      }
      try {
        await create.mutateAsync({ name, driver, config: configBody(driver, fields), secret: secretValue(), ...limitsBody() })
        leaving.current = true
        navigate(`/admin/connectors/sources/${encodeURIComponent(name)}`, { state: { added: name } })
      } catch (e) {
        if (e instanceof ApiError && e.status === 409) {
          setNameError(`A source called ${name} already exists.`)
          nameRef.current?.focus()
        } else setFailure(detailOf(e as Error))
      }
      return
    }
    const body: ConnectorSourceInput = {}
    if (connChanged) {
      body.config = configBody(driver, fields)
      if (replacing && secret) body.secret = secretValue()
    }
    Object.assign(body, limitsBody())
    try {
      await update.mutateAsync({ id: source.id, body })
      setInitial({ fields, limits })
      setStatus('Saved')
      setReplacing(false)
      setSecret('')
      titleRef.current?.focus()
    } catch (e) {
      setFailure(detailOf(e as Error))
    }
  }

  const secretValue = () => (secretMode === 'env' ? secret.trim() : secret)

  async function runTest() {
    setTestMissing('')
    setResult(null)
    if (isNew) {
      const m = missingFields()
      if (m.words.length) {
        setTestMissing(`Add ${listWords(m.words)} to test first.`)
        fieldRefs.current[m.first ?? '']?.focus()
        return
      }
    }
    const body: ConnectorSourceInput = { driver, config: configBody(driver, fields), name: isNew ? name || undefined : undefined }
    if (replacing && secret) body.secret = secretValue()
    try {
      setResult(await test.mutateAsync({ source: source?.id, body }))
    } catch (e) {
      setResult({ ok: false, error: detailOf(e as Error), relations: 0, covered: 0, roleWider: false })
    }
  }

  async function doDelete() {
    if (!source) return
    const names = (sources.data ?? []).map((s) => s.name).sort()
    const i = names.indexOf(source.name)
    nextAfterDelete.current = names[i + 1] ?? names[i - 1] ?? null
    try {
      await remove.mutateAsync(source.id)
      close(source.name)
    } catch (e) {
      setFailure(detailOf(e as Error))
      setAsking(null)
    }
  }

  const grants = sortGrants(source?.grants ?? [])
  const inUse = (source?.usage?.drops ?? 0) > 0
  // The drops that read it, for the refusal to delete: those its queries are in.
  const readers = useQueryApprovals({ source: source?.id }, !!source && inUse && asking === 'delete')
  const readerSlugs = [...new Set((readers.data?.pages.flatMap((p) => p.items) ?? []).map((q) => q.drop.slug))].sort()
  const recheck = useRecheck()
  const [recheckLine, setRecheckLine] = useState('')

  const foot = (
    <div className="space-y-2">
      <p role="status" className="text-xs text-muted-foreground empty:hidden">
        {status || (dirty && !isNew && changedSections.length ? `Unsaved changes to ${listWords(changedSections)}.` : isNew ? 'Only admins can use a new source until you add a grant.' : '')}
      </p>
      {missing && <FieldError id={`${ids}-missing`}>{missing}</FieldError>}
      {failure && (
        <div ref={failureRef} tabIndex={-1} role="alert" className="outline-none">
          <Note tone="danger">
            <p>{failure}</p>
          </Note>
        </div>
      )}
      {asking === 'close' ? (
        <div className="flex flex-wrap items-center justify-end gap-2">
          <p className="mr-auto text-sm">
            {isNew ? `Close without saving? ${name ? `${name} is not added.` : 'This source is not added.'}` : `Close without saving? Changes to ${listWords(changedSections)} are not saved.`}
          </p>
          <Button variant="outline" onClick={() => close()}>
            Close without saving
          </Button>
          <Button ref={keepRef} onClick={() => setAsking(null)}>
            Keep editing
          </Button>
        </div>
      ) : asking === 'delete' && source ? (
        inUse ? (
          <div className="space-y-2">
            <Note tone="danger" role="alert">
              <p className="font-semibold">{source.name} is still in use.</p>
              <p>Kept versions of these drops read this source. Delete those versions or drops first.</p>
              {readerSlugs.length > 0 && (
                <ul className="list-disc pl-5">
                  {readerSlugs.slice(0, 8).map((d) => (
                    <li key={d} className="font-mono text-xs">
                      {d}
                    </li>
                  ))}
                  {readerSlugs.length > 8 && <li className="list-none">and {readerSlugs.length - 8} more</li>}
                </ul>
              )}
            </Note>
            <div className="flex justify-end">
              <Button ref={cancelDeleteRef} variant="outline" onClick={() => requestClose()}>
                Cancel
              </Button>
            </div>
          </div>
        ) : (
          <div className="flex flex-wrap items-center justify-end gap-2">
            <div className="mr-auto text-sm">
              <p className="font-semibold">Delete {source.name}?</p>
              <p className="text-muted-foreground">
                Drops can no longer read it, and its credential {grants.length ? `and its ${plural(grants.length, 'grant')} are` : 'is'} erased. This can't be undone.
              </p>
            </div>
            <Button ref={cancelDeleteRef} variant="outline" onClick={() => requestClose()}>
              Cancel
            </Button>
            <Button variant="danger" loading={remove.isPending} onClick={() => void doDelete()}>
              Delete source
            </Button>
          </div>
        )
      ) : (
        <div className="flex flex-wrap items-center gap-2 max-[640px]:flex-col-reverse max-[640px]:items-stretch">
          {!isNew && (
            <Button ref={deleteRef} variant="outline" className="text-danger" onClick={() => setAsking('delete')}>
              <Trash2 aria-hidden="true" />
              Delete source…
            </Button>
          )}
          <div className="ml-auto flex gap-2 max-[640px]:ml-0 max-[640px]:flex-col-reverse">
            <Button variant="outline" disabled={create.isPending || update.isPending} onClick={requestClose}>
              Cancel
            </Button>
            <Button loading={create.isPending || update.isPending} disabled={!isNew && !(connChanged || limitsChanged)} onClick={() => void save()}>
              {isNew ? 'Add source' : 'Save'}
            </Button>
          </div>
        </div>
      )}
    </div>
  )

  const setField = (k: string, v: string) => setFields((f) => ({ ...f, [k]: v }))
  const fieldId = (k: string) => `${ids}-${k}`

  return (
    <Overlay
      title={isNew ? 'Add source' : source.name}
      titleClassName={isNew ? undefined : 'font-mono'}
      titleRef={titleRef}
      subtitle={isNew ? undefined : `${driverName(source.driver)} · ${pointsTo(source.driver, configOf(source))}`}
      onRequestClose={requestClose}
      onOpenAutoFocus={(e) => {
        if (isNew) {
          e.preventDefault()
          nameRef.current?.focus()
        } else if (added) {
          // Right after Add source the next step is one key away: the Grants section's Add grant.
          e.preventDefault()
          addGrantRef.current?.focus()
        }
      }}
      onCloseAutoFocus={(e) => {
        if (leaving.current) {
          e.preventDefault()
          return
        }
        const link = (n: string) => document.querySelector<HTMLElement>(`a[href="/admin/connectors/sources/${encodeURIComponent(n)}"]`)
        const deleted = nextAfterDelete.current !== null || remove.isSuccess
        const target = () =>
          deleted
            ? (nextAfterDelete.current && link(nextAfterDelete.current)) || document.querySelector<HTMLElement>('[data-add-source]')
            : ((source && link(source.name)) ?? document.querySelector<HTMLElement>('table[aria-label="Sources"] tbody a'))
        const back = target()
        if (back) {
          e.preventDefault()
          back.focus()
          // The list can re-render just after the window closes (the route back to it, a refetch after a
          // delete) and replace the row that took the focus, which drops it on the page. For a few frames,
          // find the row again and give it back.
          let frames = 10
          const hold = () => {
            if (document.activeElement === document.body) target()?.focus()
            if (--frames > 0) requestAnimationFrame(hold)
          }
          requestAnimationFrame(hold)
        }
      }}
      footer={foot}
    >
      <div className="space-y-6">
        <Section title="Connection" help="How dropshelf signs in. The role it signs in as is the hard limit on what any drop can read.">
          {isNew ? (
            <Field id={fieldId('name')} label="Name" hint="Lowercase letters, digits, - and _. A drop calls it by this name: dropshelf.connect('sales')." error={nameError}>
              <Input ref={nameRef} id={fieldId('name')} className="w-full font-mono" value={name} invalid={!!nameError} onChange={(e) => setName(e.target.value)} autoComplete="off" />
            </Field>
          ) : (
            <div className="space-y-1">
              <p className="text-label font-semibold">Name</p>
              <p className="font-mono text-sm">{source.name}</p>
              <p className="text-xs text-muted-foreground">Drops call this source by name, so the name can't change. To use another name, add a new source.</p>
            </div>
          )}
          <div className="space-y-1">
            <p id={fieldId('driver')} className="text-label font-semibold">
              Driver
            </p>
            {isNew ? (
              <div role="radiogroup" aria-labelledby={fieldId('driver')} className="flex gap-2">
                {(['postgres', 'snowflake'] as Driver[]).map((d) => (
                  <button
                    key={d}
                    type="button"
                    role="radio"
                    aria-checked={driver === d}
                    onClick={() => {
                      setDriver(d)
                      setFields(d === 'postgres' ? { port: '5432', sslmode: 'verify-full' } : {})
                    }}
                    className={cn('h-8 rounded-full border px-3 text-sm focus-ring', driver === d ? 'border-brand bg-accent-soft font-medium text-foreground' : 'border-input text-muted-foreground hover:text-foreground')}
                  >
                    {driverName(d)}
                  </button>
                ))}
              </div>
            ) : (
              <p className="text-sm">{driverName(driver)}</p>
            )}
          </div>
          <div className="grid gap-4 min-[640px]:grid-cols-2">
            {driverFields[driver].map((f) => (
              <Field key={f.key} id={fieldId(f.key)} label={f.label} hint={f.hint}>
                <Input
                  ref={(el) => {
                    fieldRefs.current[f.key] = el
                  }}
                  id={fieldId(f.key)}
                  className={cn('w-full', f.key === 'port' && 'w-24')}
                  inputMode={f.key === 'port' ? 'numeric' : undefined}
                  value={fields[f.key] ?? ''}
                  onChange={(e) => setField(f.key, e.target.value)}
                  autoComplete="off"
                />
              </Field>
            ))}
          </div>
          {driver === 'postgres' && (
            <>
              <Field id={fieldId('sslmode')} label="SSL mode" hint="verify-full checks the server's certificate and its host name.">
                <Select id={fieldId('sslmode')} value={fields.sslmode ?? 'verify-full'} onChange={(e) => setField('sslmode', e.target.value)}>
                  {['verify-full', 'verify-ca', 'require', 'prefer', 'disable'].map((m) => (
                    <option key={m}>{m}</option>
                  ))}
                </Select>
              </Field>
              <Field id={fieldId('rootCert')} label="Root certificate (optional)" hint="Only needed when the server's certificate is not signed by a public authority.">
                <Textarea id={fieldId('rootCert')} rows={4} className="w-full font-mono text-xs" value={fields.rootCert ?? ''} onChange={(e) => setField('rootCert', e.target.value)} />
              </Field>
            </>
          )}
          <SecretField
            id={fieldId('secret')}
            driver={driver}
            source={source}
            replacing={replacing}
            mode={secretMode}
            value={secret}
            inputRef={(el) => {
              fieldRefs.current.secret = el
            }}
            onMode={(m) => {
              setSecretMode(m)
              setSecret(m === 'env' ? '${DROPSHELF_CONNECTOR_' : '')
            }}
            onValue={setSecret}
            onReplace={() => setReplacing(true)}
            onCancel={() => {
              setReplacing(false)
              setSecret('')
            }}
          />
          <div className="space-y-2">
            <Button variant="outline" loading={test.isPending} onClick={() => void runTest()}>
              Test connection
            </Button>
            <div role="status" className="text-sm">
              {testMissing && <FieldError id={`${ids}-testmissing`}>{testMissing}</FieldError>}
              {test.isPending && <p className="text-muted-foreground">{label ? `Signing in to ${label}…` : 'Signing in…'}</p>}
              {result?.ok && (
                <p className="flex items-center gap-1.5">
                  <Check className="size-4 text-success" aria-hidden="true" />
                  Connected as {fields.user || 'the role'}. This role can read {plural(result.relations, 'table and view', 'tables and views')}.
                </p>
              )}
            </div>
            {result && !result.ok && (
              <Note tone="danger">
                <p>Could not connect to {label || 'the source'}. Check the connection's fields and the credential, then test again.</p>
                <p className="font-mono text-xs text-foreground">{result.error}</p>
              </Note>
            )}
            {result?.ok && !isNew && result.roleWider && (
              <Note tone="warning">
                <p>
                  {result.covered === 0
                    ? `This role can read ${plural(result.relations, 'table and view', 'tables and views')}; no grant covers any yet, so only admins can use ${source.name}.`
                    : `This role can read ${plural(result.relations, 'table and view', 'tables and views')}; its grants cover ${result.covered}. The role is the hard limit; consider narrowing it.`}
                </p>
              </Note>
            )}
          </div>
        </Section>

        <Section title="Limits" help={`The limits every run on ${label || 'this source'} keeps to, whatever grant it runs under.`}>
          <div className="grid gap-4 min-[640px]:grid-cols-2">
            <DurationField id={fieldId('cacheDefault')} label="Default cache time" hint="How long an answer is reused when the query sets no time." value={limits.cacheDefault} onChange={(v) => setLimits((l) => ({ ...l, cacheDefault: v }))} />
            <DurationField id={fieldId('cacheMin')} label="Minimum cache time" hint="Queries that ask for less are cached this long." value={limits.cacheMin} onChange={(v) => setLimits((l) => ({ ...l, cacheMin: v }))} />
          </div>
          {seconds(limits.cacheDefault) < seconds(limits.cacheMin) && <FieldError id={`${ids}-cache`}>The default can't be shorter than the minimum.</FieldError>}
          <div className="grid gap-4 min-[640px]:grid-cols-2">
            <NumberField id={fieldId('rows')} label="Rows per answer" hint="A query that returns more fails rather than being cut short. At most 100,000." value={limits.rows} onChange={(v) => setLimits((l) => ({ ...l, rows: v }))} />
            <NumberField id={fieldId('mb')} label="Size per answer" unit="MB" hint="At most 50 MB." value={limits.mb} onChange={(v) => setLimits((l) => ({ ...l, mb: v }))} />
            <NumberField id={fieldId('timeout')} label="Timeout" unit="seconds" hint="At most 5 minutes." value={limits.timeout} onChange={(v) => setLimits((l) => ({ ...l, timeout: v }))} />
            <NumberField id={fieldId('conns')} label="Connections at once" hint="Per server. At most 32." value={limits.conns} onChange={(v) => setLimits((l) => ({ ...l, conns: v }))} />
          </div>
        </Section>

        {source && (
          <Section title="Grants" help={`Who may use ${source.name}, what each may read and how their queries are approved. Set on the Grants tab.`}>
            {grants.length === 0 ? (
              <div className="grid place-items-center gap-2 rounded-card border border-dashed border-input p-6 text-center">
                <span className="grid size-10 place-items-center rounded-full bg-accent-soft text-brand">
                  <Users className="size-5" aria-hidden="true" />
                </span>
                <p className="text-base font-semibold">Admins only until you add a grant</p>
                <p className="max-w-md text-sm text-muted-foreground">Add who may use it, with what they may read and the rules their queries follow.</p>
                <Button ref={addGrantRef} onClick={() => navigate(`/admin/connectors/grants?source=${encodeURIComponent(source.name)}&new`)}>
                  Add grant
                </Button>
              </div>
            ) : (
              <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-sm">
                <p>
                  {plural(grants.length, 'grant')}: {listWords([...grants.slice(0, 3).map(whoName), ...(grants.length > 3 ? [`${grants.length - 3} more`] : [])])}.
                </p>
                <Link to={`/admin/connectors/grants?source=${encodeURIComponent(source.name)}`} className="text-brand underline-offset-2 hover:underline focus-ring">
                  See them on the Grants tab
                </Link>
                <Button ref={addGrantRef} size="sm" variant="outline" onClick={() => navigate(`/admin/connectors/grants?source=${encodeURIComponent(source.name)}&new`)}>
                  Add grant
                </Button>
              </div>
            )}
            <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
              <p role="status" className="mr-auto">
                {recheckLine || `Re-checks every query on ${source.name} against its grants now.`}
              </p>
              <Button
                size="sm"
                variant="outline"
                aria-label={`Check the queries on ${source.name} again`}
                loading={recheck.isPending}
                onClick={() =>
                  recheck.mutate(source.id, {
                    onSuccess: (r) => setRecheckLine(r.recheckError ? r.recheckError : `Checked again. ${impactSentence(r.impact, 'checked')}`),
                    onError: (e) => setRecheckLine(`Checking again failed. ${detailOf(e)}`),
                  })
                }
              >
                Check again
              </Button>
            </div>
          </Section>
        )}
      </div>
    </Overlay>
  )
}

function Section({ title, help, children }: { title: string; help: string; children: ReactNode }) {
  const id = useId()
  return (
    <section aria-labelledby={id} className="space-y-4 border-b pb-6 last:border-b-0 last:pb-0">
      <div>
        <h3 id={id} className="text-base font-semibold">
          {title}
        </h3>
        <p className="text-xs text-muted-foreground">{help}</p>
      </div>
      {children}
    </section>
  )
}

function Field({ id, label, hint, error, children }: { id: string; label: string; hint?: string; error?: string; children: ReactNode }) {
  return (
    <div className="space-y-1">
      <label htmlFor={id} className="block text-label font-semibold">
        {label}
      </label>
      {children}
      {error ? <FieldError id={`${id}-error`}>{error}</FieldError> : hint ? <p className="text-xs text-muted-foreground">{hint}</p> : null}
    </div>
  )
}

function NumberField({ id, label, hint, unit, value, onChange }: { id: string; label: string; hint: string; unit?: string; value: string; onChange: (v: string) => void }) {
  return (
    <Field id={id} label={label} hint={hint}>
      <span className="flex items-center gap-2">
        <Input id={id} inputMode="numeric" className="w-28 tabular-nums" value={value} onChange={(e) => onChange(e.target.value.replace(/[^\d.]/g, ''))} />
        {unit && <span className="text-sm text-muted-foreground">{unit}</span>}
      </span>
    </Field>
  )
}

function DurationField({ id, label, hint, value, onChange }: { id: string; label: string; hint: string; value: { n: number; unit: Unit }; onChange: (v: { n: number; unit: Unit }) => void }) {
  return (
    <Field id={id} label={label} hint={hint}>
      <span className="flex items-center gap-2">
        <Input id={id} inputMode="numeric" className="w-24 tabular-nums" value={String(value.n)} onChange={(e) => onChange({ ...value, n: Number(e.target.value.replace(/\D/g, '')) || 0 })} />
        <Select aria-label={`${label} unit`} value={value.unit} onChange={(e) => onChange({ ...value, unit: e.target.value as Unit })}>
          <option value="s">seconds</option>
          <option value="m">minutes</option>
          <option value="h">hours</option>
        </Select>
      </span>
    </Field>
  )
}

/**
 * SecretField writes a credential once and never shows it again: a new source types it, an added one
 * shows "Set" with Replace. A reference to the server's environment shows its name, which is no secret.
 */
function SecretField({
  id,
  driver,
  source,
  replacing,
  mode,
  value,
  inputRef,
  onMode,
  onValue,
  onReplace,
  onCancel,
}: {
  id: string
  driver: Driver
  source: ConnectorSource | null
  replacing: boolean
  mode: 'value' | 'env'
  value: string
  inputRef: (el: HTMLInputElement | HTMLTextAreaElement | null) => void
  onMode: (m: 'value' | 'env') => void
  onValue: (v: string) => void
  onReplace: () => void
  onCancel: () => void
}) {
  const label = secretLabel(driver)
  if (!replacing && source) {
    const env = source.secret.startsWith('env:') ? source.secret.slice(4) : ''
    return (
      <div className="space-y-1">
        <p className="text-label font-semibold">{label}</p>
        <div className="flex items-center gap-2 text-sm">
          <Check className="size-4 text-success" aria-hidden="true" />
          {env ? (
            <span>
              From the environment: <code className="font-mono">{`\${${env}}`}</code>
            </span>
          ) : (
            <span>Set</span>
          )}
          <Button size="sm" variant="outline" className="ml-auto" aria-label={`Replace the ${label.toLowerCase()} of ${source.name}`} onClick={onReplace}>
            Replace
          </Button>
        </div>
      </div>
    )
  }
  return (
    <div className="space-y-1">
      <div className="flex items-center gap-2">
        <label htmlFor={id} className="text-label font-semibold">
          {mode === 'env' ? 'Environment variable' : label}
        </label>
        <div className="ml-auto flex overflow-hidden rounded-md border text-xs" aria-label="Credential">
          {(['value', 'env'] as const).map((m) => (
            <button key={m} type="button" aria-pressed={mode === m} onClick={() => onMode(m)} className={cn('h-7 px-2 focus-ring', mode === m ? 'bg-muted font-medium text-foreground' : 'text-muted-foreground')}>
              {m === 'env' ? 'From the environment' : `Type the ${label.toLowerCase()}`}
            </button>
          ))}
        </div>
        {source && (
          <Button size="sm" variant="ghost" onClick={onCancel}>
            Cancel
          </Button>
        )}
      </div>
      {mode === 'env' ? (
        <Input ref={inputRef} id={id} className="w-full font-mono" value={value} onChange={(e) => onValue(e.target.value)} autoComplete="off" />
      ) : driver === 'snowflake' ? (
        <Textarea ref={inputRef} id={id} rows={6} className="w-full font-mono text-xs" value={value} onChange={(e) => onValue(e.target.value)} />
      ) : (
        <Input ref={inputRef} id={id} type="password" className="w-full" value={value} onChange={(e) => onValue(e.target.value)} autoComplete="new-password" />
      )}
      <p className="text-xs text-muted-foreground">
        {mode === 'env'
          ? 'Read from the server\'s environment when the source opens. The name must start with DROPSHELF_CONNECTOR_.'
          : driver === 'snowflake'
            ? 'A PKCS#8 private key in PEM. Snowflake signs in with a key pair only.'
            : 'Sealed on the server and never shown again.'}
      </p>
    </div>
  )
}
