import { Check, Plus } from 'lucide-react'
import { useState } from 'react'
import { detailOf } from '../../api/client'
import { useTestFields } from '../../api/connectors'
import { useInstance } from '../../api/queries'
import type { ConnectorSource, ConnectorSourceInput, ConnectorTest } from '../../api/types'
import { doorKey, httpConfigOf, httpSignInWord } from '../../lib/connectors'
import { aCredential, configOf, credentialNeed, credentialWord, headerError, headersWrong, missingOf, type HeaderRow, type HttpForm } from '../../lib/httpForm'
import Button from '../ui/Button'
import Checkbox from '../ui/Checkbox'
import { FieldRow, FieldRows } from '../ui/FieldRows'
import { Input, Textarea } from '../ui/Input'
import Segmented from '../ui/Segmented'
import { FieldError, Note, Opt } from './bits'
import { Field } from './DatabaseForm'

const capital = (s: string) => s.charAt(0).toUpperCase() + s.slice(1)

/** sentence is the server's words for a failure as a sentence: they arrive with no capital and no full stop. */
const sentence = (s: string | undefined) => {
  const t = (s ?? '').trim()
  return t ? capital(t) + (/[.!?]$/.test(t) ? '' : '.') : ''
}

const signIns = ['none', 'bearer', 'basic', 'header'] as const

/**
 * HttpFields is the connection of a source that is an API, as its Add window and its Connection tab
 * both show it: where the API is, how the source signs in, the credential, the headers every call
 * carries, which network it is on, and what is written for whoever writes its calls. Test sends one
 * GET with what is typed.
 *
 * The credential is typed once and never shown again. Changing where it would be sent (the address's
 * host, the sign-in, the user, the header's name, the root certificate) does not keep it: the server
 * refuses such a save without it, so the field opens and says why.
 */
export default function HttpFields({
  ids,
  source,
  label,
  form,
  onChange,
  secret,
  onSecret,
  replacing,
  onReplacing,
}: {
  ids: string
  source: ConnectorSource | null
  /** label is the source's name, for the sentences that name it. */
  label: string
  form: HttpForm
  onChange: (f: HttpForm) => void
  secret: string
  onSecret: (s: string) => void
  replacing: boolean
  onReplacing: (on: boolean) => void
}) {
  const instance = useInstance()
  const rules = instance.data?.platform.connectors.http
  // An instance that says nothing of its rules forbids nothing here: the server refuses what it must.
  const mayBePrivate = rules === undefined || rules.allowPrivate === true
  const mayBePlain = rules?.allowHttp === true
  const test = useTestFields()
  // A result is about the fields it was asked with: it is shown only while they are as they were.
  const [tested, setTested] = useState<{ key: string; result: ConnectorTest } | null>(null)
  const [testMissing, setTestMissing] = useState('')
  const id = (k: string) => `${ids}-${k}`
  const focus = (field: string) => document.getElementById(id(field))?.focus()
  const need = credentialNeed(source, form)
  const word = credentialWord(form.auth)
  const plain = form.baseUrl.trim().toLowerCase().startsWith('http://')
  const open = form.auth !== 'none' && (need.mustType || replacing)
  const key = JSON.stringify([form, open ? secret : ''])
  const result = tested?.key === key ? tested.result : null

  /** set takes a change to the fields. A credential typed for a field that the change closes is forgotten with it. */
  function set(patch: Partial<HttpForm>) {
    const next = { ...form, ...patch }
    const stays = next.auth !== 'none' && next.auth === form.auth && (credentialNeed(source, next).mustType || replacing)
    // On a saved source, a credential typed for one place is not carried to another: the server asks
    // for it again when the address or the sign-in moves, and typing it here once is not that.
    const moves = source !== null && doorKey(configOf(form)) !== doorKey(configOf(next))
    if ((!stays || moves) && secret) onSecret('')
    if (next.auth !== form.auth && replacing) onReplacing(false)
    setTestMissing('')
    onChange(next)
  }

  async function runTest() {
    setTestMissing('')
    setTested(null)
    const missing = missingOf(form)
    if (missing.length) {
      setTestMissing(`Add ${missing[0].word} to test first.`)
      focus(missing[0].field)
      return
    }
    if (need.mustType && !secret) {
      setTestMissing(`Add ${aCredential(form.auth)} to test first.`)
      focus('secret')
      return
    }
    if (headersWrong(form)) {
      setTestMissing('Fix the fixed headers to test first.')
      return
    }
    const body: ConnectorSourceInput = { driver: 'http', config: configOf(form) as unknown as ConnectorSourceInput['config'] }
    if (!source && label) body.name = label
    if (open && secret) body.secret = secret
    try {
      setTested({ key, result: await test.mutateAsync({ source: source?.id, body }) })
    } catch (e) {
      setTested({ key, result: { ok: false, error: detailOf(e as Error), relations: 0, covered: 0, roleWider: false } })
    }
  }

  const refusedCredential = !!result && !result.ok && (result.status === 401 || result.status === 403) && form.auth !== 'none'

  return (
    <div className="space-y-4">
      <Field id={id('baseUrl')} label="Base address" hint={plain ? undefined : "Every call's path is added to it."} error={plain && !mayBePlain ? 'This instance takes https addresses only.' : undefined}>
        <Input
          id={id('baseUrl')}
          aria-describedby={plain && !mayBePlain ? `${id('baseUrl')}-error` : undefined}
          className="w-full font-mono"
          value={form.baseUrl}
          invalid={plain && !mayBePlain}
          onChange={(e) => set({ baseUrl: e.target.value })}
          placeholder="https://api.example.com"
          autoComplete="off"
        />
      </Field>
      {plain && mayBePlain && <Note tone="warning">{form.auth === 'none' ? 'This address has no TLS.' : 'This address has no TLS. The credential is sent to it as it is.'}</Note>}

      <div className="grid justify-items-start gap-1.5">
        <p aria-hidden="true" className="text-label font-medium">
          Sign-in
        </p>
        <Segmented label="Sign-in" value={form.auth} onChange={(a) => set({ auth: a })} options={signIns.map((a) => ({ value: a, label: a === 'none' ? 'None' : httpSignInWord(a) }))} className="max-w-full" />
      </div>
      {form.auth === 'basic' && (
        <Field id={id('user')} label="User">
          <Input id={id('user')} className="w-full" value={form.user} onChange={(e) => set({ user: e.target.value })} autoComplete="off" />
        </Field>
      )}
      {form.auth === 'header' && (
        <Field id={id('header')} label="Header name" hint="The header the credential is sent in, such as X-Api-Key.">
          <Input id={id('header')} className="w-full font-mono" value={form.header} onChange={(e) => set({ header: e.target.value })} autoComplete="off" />
        </Field>
      )}

      {form.auth !== 'none' && !open && source && (
        <div className="grid gap-1.5">
          <p className="text-label font-medium">{capital(word)}</p>
          <div className="flex items-center gap-2 text-label">
            <Check className="size-4 text-success" aria-hidden="true" />
            <span>Set</span>
            <Button size="sm" variant="secondary" className="ml-auto" aria-label={`Replace the ${word} of ${source.name}`} onClick={() => onReplacing(true)}>
              Replace
            </Button>
          </div>
        </div>
      )}
      {open && (
        <div className="grid gap-1.5">
          {need.retype && source && <Note tone="warning">The stored {credentialWord(httpConfigOf(source).auth)} is not kept: it would be sent somewhere else. Type it again.</Note>}
          <div className="flex flex-wrap items-center gap-2">
            <label htmlFor={id('secret')} className="text-label font-medium">
              {capital(word)}
            </label>
            {source && !need.mustType && (
              <Button
                size="sm"
                variant="ghost"
                className="ml-auto"
                onClick={() => {
                  onReplacing(false)
                  onSecret('')
                }}
              >
                Cancel
              </Button>
            )}
          </div>
          <Input
            id={id('secret')}
            type="password"
            className="w-full"
            value={secret}
            onChange={(e) => onSecret(e.target.value)}
            autoComplete="new-password"
          />
          <p className="text-xs text-text-muted">Sealed and never shown again.</p>
        </div>
      )}

      <div className="grid gap-1.5">
        <p id={id('headers')} className="text-label font-medium">
          Fixed headers
          <Opt />
        </p>
        <FieldRows
          labelledBy={id('headers')}
          columns={['Name', 'Value']}
          add={
            <Button variant="secondary" size="sm" disabled={form.headers.length >= 20} onClick={() => set({ headers: [...form.headers, { name: '', value: '' }] })}>
              <Plus aria-hidden="true" />
              Add header
            </Button>
          }
        >
          {form.headers.map((h, i) => {
            const error = headerError(form.headers, i, form)
            const change = (patch: Partial<HeaderRow>) => set({ headers: form.headers.map((x, j) => (j === i ? { ...x, ...patch } : x)) })
            return (
              <FieldRow key={i} error={error} errorId={id(`h${i}-error`)} removeLabel={`Remove header ${i + 1}`} onRemove={() => set({ headers: form.headers.filter((_, j) => j !== i) })}>
                <Input aria-label={`Header ${i + 1} name`} aria-describedby={error ? id(`h${i}-error`) : undefined} invalid={!!error} className="w-full min-w-0 font-mono" value={h.name} onChange={(e) => change({ name: e.target.value })} autoComplete="off" spellCheck={false} />
                <Input aria-label={`Header ${i + 1} value`} className="w-full min-w-0 font-mono" value={h.value} onChange={(e) => change({ value: e.target.value })} autoComplete="off" spellCheck={false} />
              </FieldRow>
            )
          })}
        </FieldRows>
        <p className="text-xs text-text-muted">Sent with every call, 20 at most. A credential goes under Sign-in, not here.</p>
      </div>

      <div className="grid gap-1">
        {/* A source already on the private network can always be taken off it, also where the instance no longer allows one there. */}
        <Checkbox label="On our private network" className="text-label font-medium" aria-describedby={id('private-hint')} checked={form.private} disabled={!mayBePrivate && !form.private} onCheckedChange={(on) => set({ private: on === true })} />
        <p id={id('private-hint')} className="pl-6 text-xs text-text-muted">
          {mayBePrivate
            ? 'Lets calls reach private addresses. Leave it off for an API on the internet.'
            : form.private
              ? 'This instance no longer lets a source reach the private network. Untick this to save.'
              : 'This instance does not let a source reach the private network.'}
        </p>
      </div>

      <Field id={id('rootCert')} label="Root certificate" optional hint="A certificate authority in PEM, for an API served under a private one.">
        <Textarea id={id('rootCert')} rows={3} className="w-full font-mono text-xs" value={form.rootCert} onChange={(e) => set({ rootCert: e.target.value })} />
      </Field>
      <Field id={id('checkPath')} label="Check path" optional hint="Test sends a GET here, or to the base address when this is empty.">
        <Input id={id('checkPath')} className="w-full font-mono" value={form.checkPath} onChange={(e) => set({ checkPath: e.target.value })} placeholder="/health" autoComplete="off" />
      </Field>
      <Field id={id('note')} label="Note" optional hint="Whoever writes a drop's calls reads this.">
        <Textarea id={id('note')} rows={2} className="w-full" value={form.note} onChange={(e) => set({ note: e.target.value })} />
      </Field>
      <Field id={id('docs')} label="Documentation" optional hint="The address of the API's own documentation.">
        <Input id={id('docs')} className="w-full" value={form.docs} onChange={(e) => set({ docs: e.target.value })} placeholder="https://docs.example.com/api" autoComplete="off" />
      </Field>

      <div className="space-y-2">
        <Button variant="secondary" loading={test.isPending} onClick={() => void runTest()}>
          Test
        </Button>
        <div role="status" className="text-label">
          {testMissing && <FieldError id={id('testmissing')}>{testMissing}</FieldError>}
          {test.isPending && <p className="text-text-muted">{label ? `Asking ${label}…` : 'Asking the API…'}</p>}
          {result?.ok && (
            <p className="flex items-center gap-1.5">
              <Check className="size-4 text-success" aria-hidden="true" />
              <span className="tabular-nums">
                Answered {result.status ?? 200} in {result.tookMs ?? 0} ms.
              </span>
            </p>
          )}
        </div>
        {result && !result.ok && (
          <Note tone="danger">
            <p>{refusedCredential ? `The credential was refused (${result.status}).` : sentence(result.error) || 'No answer from the API.'}</p>
          </Note>
        )}
      </div>
    </div>
  )
}
