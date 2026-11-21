import { Check } from 'lucide-react'
import { useEffect, useId, useRef, useState, type ReactNode } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, detailOf } from '../../api/client'
import { useCreateSource, useTestFields, useUpdateSource } from '../../api/connectors'
import type { ConnectorSource, ConnectorSourceInput, ConnectorTest } from '../../api/types'
import { configOf, driverName, listWords, plural, seconds, sourcePath, splitDuration, type Unit } from '../../lib/connectors'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import { Input, Select, Textarea } from '../ui/Input'
import Overlay from '../ui/Overlay'
import { FieldError, Note } from './bits'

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
    { key: 'account', label: 'Account', hint: 'Like myorg-myaccount.', required: true },
    { key: 'user', label: 'User', required: true },
    { key: 'role', label: 'Role', required: true },
    { key: 'warehouse', label: 'Warehouse', required: true },
    { key: 'database', label: 'Database', hint: 'Used for names without a database.', required: true },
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

/** AddDatabase is the form for a new database, in its window over the Sources list (/admin/connectors/new). */
export function AddDatabase() {
  return <DatabaseForm source={null} />
}

/**
 * DatabaseEditor is a database's Connection and Limits tabs. It stays mounted while the source's page
 * is open, whichever tab shows, so what was typed on one tab is kept while the admin looks at another,
 * and one Save saves both. onDirty tells the page which tabs have unsaved changes, so leaving can ask.
 */
export default function DatabaseEditor(props: { source: ConnectorSource; tab: string; onSaved: () => void; onDiscard: () => void; onDirty: (sections: string[]) => void }) {
  return <DatabaseForm {...props} />
}

function DatabaseForm({ source, tab, onSaved, onDiscard, onDirty }: { source: ConnectorSource | null; tab?: string; onSaved?: () => void; onDiscard?: () => void; onDirty?: (sections: string[]) => void }) {
  const navigate = useNavigate()
  const create = useCreateSource()
  const update = useUpdateSource()
  const test = useTestFields()
  const isNew = source === null

  const [driver, setDriver] = useState<Driver>((source?.driver as Driver) ?? 'postgres')
  const [name, setName] = useState(source?.name ?? '')
  const [fields, setFields] = useState<Fields>(() => fieldsOf(source))
  const [secretMode, setSecretMode] = useState<'value' | 'env'>('value')
  const [secret, setSecret] = useState('')
  const [replacing, setReplacing] = useState(isNew)
  const [limits, setLimits] = useState<Limits>(() => limitsOf(source))
  // initial is what is saved, which the fields are compared with.
  const [initial] = useState(() => ({ fields: fieldsOf(source), limits: limitsOf(source) }))
  const [missing, setMissing] = useState('')
  const [nameError, setNameError] = useState('')
  const [failure, setFailure] = useState('')
  const [asking, setAsking] = useState(false)
  const [result, setResult] = useState<ConnectorTest | null>(null)
  const [testMissing, setTestMissing] = useState('')
  const nameRef = useRef<HTMLInputElement>(null)
  // leaving is set when Add source hands over to the new source's page, which takes the focus.
  const leaving = useRef(false)
  const keepRef = useRef<HTMLButtonElement>(null)
  const failureRef = useRef<HTMLDivElement>(null)
  const fieldRefs = useRef<Record<string, HTMLInputElement | HTMLTextAreaElement | null>>({})
  const ids = useId()

  const connChanged = isNew || JSON.stringify(fields) !== JSON.stringify(initial.fields) || (replacing && secret !== '')
  const limitsChanged = !isNew && JSON.stringify(limits) !== JSON.stringify(initial.limits)
  const dirty = isNew ? name !== '' || secret !== '' || JSON.stringify(fields) !== JSON.stringify(initial.fields) : connChanged || limitsChanged
  const changedSections = [!isNew && connChanged && 'Connection', limitsChanged && 'Limits'].filter(Boolean) as string[]
  const changedKey = changedSections.join(',')
  const label = source?.name ?? name

  useEffect(() => {
    if (asking) keepRef.current?.focus()
  }, [asking])
  useEffect(() => {
    if (failure) failureRef.current?.focus()
  }, [failure])
  useEffect(() => {
    // Only a change in what is unsaved is told: onDirty is the page's own setter, which stays the same.
    onDirty?.(changedKey ? changedKey.split(',') : [])
  }, [changedKey, onDirty])

  const close = () => navigate('/admin/connectors')
  const requestClose = () => {
    if (asking) setAsking(false)
    else if (dirty) setAsking(true)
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

  /** limitsBody is the limits that changed. A new source sends none: it starts from the instance's own. */
  const limitsBody = (): ConnectorSourceInput => {
    const out: ConnectorSourceInput = {}
    if (isNew) return out
    const i = initial.limits
    if (JSON.stringify(limits.cacheDefault) !== JSON.stringify(i.cacheDefault)) out.cacheDefault = `${limits.cacheDefault.n}${limits.cacheDefault.unit}`
    if (JSON.stringify(limits.cacheMin) !== JSON.stringify(i.cacheMin)) out.cacheMin = `${limits.cacheMin.n}${limits.cacheMin.unit}`
    if (limits.rows !== i.rows) out.maxRows = Number(limits.rows)
    if (limits.mb !== i.mb) out.maxBytes = Math.round(Number(limits.mb) * MB)
    if (limits.timeout !== i.timeout) out.timeout = `${Number(limits.timeout)}s`
    if (limits.conns !== i.conns) out.maxConcurrent = Number(limits.conns)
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
        await create.mutateAsync({ name, driver, config: configBody(driver, fields), secret: secretValue() })
        leaving.current = true
        // The next step for a new database is its first grant.
        navigate(sourcePath(name, 'grants'), { state: { added: name } })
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
      // The sources are read again before this resolves, so the page hands back what was saved.
      await update.mutateAsync({ id: source.id, body })
      onSaved?.()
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

  const setField = (k: string, v: string) => setFields((f) => ({ ...f, [k]: v }))
  const fieldId = (k: string) => `${ids}-${k}`
  const saving = create.isPending || update.isPending

  const problems = (
    <>
      {missing && <FieldError id={`${ids}-missing`}>{missing}</FieldError>}
      {failure && (
        <div ref={failureRef} tabIndex={-1} role="alert" className="outline-none">
          <Note tone="danger">
            <p>{failure}</p>
          </Note>
        </div>
      )}
    </>
  )

  const connection = (
    <div className="space-y-4">
      {isNew && (
        <>
          <Field id={fieldId('name')} label="Name" hint="Lowercase letters, digits, - and _. It cannot be changed later." error={nameError}>
            <Input ref={nameRef} id={fieldId('name')} className="w-full font-mono" value={name} invalid={!!nameError} onChange={(e) => setName(e.target.value)} autoComplete="off" />
          </Field>
          <div className="space-y-1">
            <p id={fieldId('driver')} className="text-label font-semibold">
              Driver
            </p>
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
          </div>
        </>
      )}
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
          <Field id={fieldId('sslmode')} label="SSL mode">
            <Select id={fieldId('sslmode')} value={fields.sslmode ?? 'verify-full'} onChange={(e) => setField('sslmode', e.target.value)}>
              {['verify-full', 'verify-ca', 'require', 'prefer', 'disable'].map((m) => (
                <option key={m}>{m}</option>
              ))}
            </Select>
          </Field>
          <Field id={fieldId('rootCert')} label="Root certificate (optional)">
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
              Connected as {fields.user || 'the role'}. This role can read {plural(result.relations ?? 0, 'table and view', 'tables and views')}.
            </p>
          )}
        </div>
        {result && !result.ok && (
          <Note tone="danger">
            <p>Could not connect to {label || 'the source'}.</p>
            <p className="font-mono text-xs text-foreground">{result.error}</p>
          </Note>
        )}
        {result?.ok && !isNew && result.roleWider && (
          <Note tone="warning">
            <p>
              {result.covered === 0
                ? `No grant covers any of them yet, so only admins can use ${source.name}.`
                : `Its grants cover ${result.covered}. The role is the hard limit; consider narrowing it.`}
            </p>
          </Note>
        )}
      </div>
    </div>
  )

  if (isNew) {
    return (
      <Overlay
        title="Add database"
        onRequestClose={requestClose}
        onOpenAutoFocus={(e) => {
          e.preventDefault()
          nameRef.current?.focus()
        }}
        onCloseAutoFocus={(e) => {
          // The new source's page takes the focus; otherwise it goes back to Add source.
          if (leaving.current) e.preventDefault()
        }}
        returnFocus={() => document.querySelector<HTMLElement>('[data-add-source]')}
        footer={
          <div className="space-y-2">
            {problems}
            {asking ? (
              <div className="flex flex-wrap items-center justify-end gap-2">
                <p className="mr-auto text-sm">Close without saving? {name ? `${name} is not added.` : 'This source is not added.'}</p>
                <Button variant="outline" onClick={close}>
                  Close without saving
                </Button>
                <Button ref={keepRef} onClick={() => setAsking(false)}>
                  Keep editing
                </Button>
              </div>
            ) : (
              <div className="flex justify-end gap-2 max-[640px]:flex-col-reverse">
                <Button variant="outline" disabled={saving} onClick={requestClose}>
                  Cancel
                </Button>
                <Button loading={saving} onClick={() => void save()}>
                  Add source
                </Button>
              </div>
            )}
          </div>
        }
      >
        {connection}
      </Overlay>
    )
  }

  const shown = tab === 'connection' || tab === 'limits'
  return (
    <>
      {tab === 'connection' && <div className="max-w-2xl">{connection}</div>}
      {tab === 'limits' && (
        <div className="max-w-2xl space-y-4">
          <div className="grid gap-4 min-[640px]:grid-cols-2">
            <DurationField id={fieldId('cacheDefault')} label="Default cache time" hint="Used when a query sets no time." value={limits.cacheDefault} onChange={(v) => setLimits((l) => ({ ...l, cacheDefault: v }))} />
            <DurationField id={fieldId('cacheMin')} label="Minimum cache time" hint="A query that asks for less gets this." value={limits.cacheMin} onChange={(v) => setLimits((l) => ({ ...l, cacheMin: v }))} />
          </div>
          {seconds(limits.cacheDefault) < seconds(limits.cacheMin) && <FieldError id={`${ids}-cache`}>The default can't be shorter than the minimum.</FieldError>}
          <div className="grid gap-4 min-[640px]:grid-cols-2">
            <NumberField id={fieldId('rows')} label="Rows per answer" hint="At most 100,000. A query that returns more fails." value={limits.rows} onChange={(v) => setLimits((l) => ({ ...l, rows: v }))} />
            <NumberField id={fieldId('mb')} label="Size per answer" unit="MB" hint="At most 50 MB." value={limits.mb} onChange={(v) => setLimits((l) => ({ ...l, mb: v }))} />
            <NumberField id={fieldId('timeout')} label="Timeout" unit="seconds" hint="At most 5 minutes." value={limits.timeout} onChange={(v) => setLimits((l) => ({ ...l, timeout: v }))} />
            <NumberField id={fieldId('conns')} label="Connections at once" hint="At most 32." value={limits.conns} onChange={(v) => setLimits((l) => ({ ...l, conns: v }))} />
          </div>
        </div>
      )}
      {/* One Save for both tabs. While something is unsaved it shows on every tab of the source. */}
      {(shown || dirty) && (
        <div className="mt-6 max-w-2xl space-y-2 border-t pt-4">
          {problems}
          <div className="flex flex-wrap items-center justify-end gap-2">
            <p role="status" className="mr-auto text-sm text-muted-foreground empty:hidden">
              {dirty ? `Unsaved changes to ${listWords(changedSections)}.` : ''}
            </p>
            {dirty && (
              <Button variant="outline" disabled={saving} onClick={onDiscard}>
                Discard
              </Button>
            )}
            <Button loading={saving} disabled={!dirty} onClick={() => void save()}>
              Save
            </Button>
          </div>
        </div>
      )}
    </>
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
          ? 'The name must start with DROPSHELF_CONNECTOR_.'
          : driver === 'snowflake'
            ? 'A PKCS#8 private key in PEM.'
            : 'Sealed and never shown again.'}
      </p>
    </div>
  )
}
