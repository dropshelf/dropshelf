import { useEffect, useId, useRef, useState } from 'react'
import { detailOf } from '../../api/client'
import { useUpdateSource } from '../../api/connectors'
import type { ConnectorSource, ConnectorSourceInput } from '../../api/types'
import { listWords, seconds, splitDuration, type Unit } from '../../lib/connectors'
import Button from '../ui/Button'
import { FieldError, Note } from './bits'
import { DurationField, NumberField } from './DatabaseForm'
import { configOf, credentialNeed, credentialWord, formOf, headersWrong, missingOf, type HttpForm } from '../../lib/httpForm'
import HttpFields from './HttpFields'

const MB = 2 ** 20

type Limits = { cacheDefault: { n: number; unit: Unit }; cacheMin: { n: number; unit: Unit }; mb: string; timeout: string; calls: string }

const limitsOf = (s: ConnectorSource): Limits => ({
  cacheDefault: splitDuration(s.cacheDefault),
  cacheMin: splitDuration(s.cacheMin),
  mb: String(Math.round((s.maxBytes / MB) * 10) / 10),
  timeout: String(seconds(splitDuration(s.timeout))),
  calls: String(s.maxConcurrent),
})

// A limit as it was typed: more than nothing, and a number. The field keeps digits and dots, so
// "1..2" and "" can be typed, and neither may reach the server, which would read it as left out.
const aNumber = (v: string) => /^(\d+\.?\d*|\.\d+)$/.test(v) && Number(v) > 0

/**
 * limitWrong is the first limit that was changed and cannot be sent as it is typed, and the words to
 * say so. A limit left as it was opened is not sent, so it is not judged: a stored value the field
 * cannot show, such as a timeout of 1m30s, must not stand in the way of saving another.
 */
function limitWrong(l: Limits, was: Limits): { field: string; words: string } | null {
  if (l.mb !== was.mb && !aNumber(l.mb)) return { field: 'mb', words: 'Size per answer must be a number above zero.' }
  if (l.timeout !== was.timeout && !aNumber(l.timeout)) return { field: 'timeout', words: 'Timeout must be a number above zero.' }
  if (l.calls !== was.calls && (!/^\d+$/.test(l.calls) || Number(l.calls) < 1)) return { field: 'calls', words: 'Calls at once must be a whole number, 1 or more.' }
  return null
}

/**
 * HttpEditor is the Connection and Limits tabs of a source that is an API. It stays mounted while
 * the source's page is open, whichever tab shows, so what was typed on one tab is kept while the
 * admin looks at another, and one Save saves both. onDirty tells the page which tabs have unsaved
 * changes, so leaving can ask.
 *
 * A change that would send the stored credential somewhere else does not keep it: Save waits until
 * it is typed again, as the server would refuse the save without it.
 */
export default function HttpEditor({ source, tab, onSaved, onDiscard, onDirty }: { source: ConnectorSource; tab: string; onSaved: () => void; onDiscard: () => void; onDirty: (sections: string[]) => void }) {
  const update = useUpdateSource()
  const ids = useId()
  const [initial] = useState(() => ({ form: formOf(source), limits: limitsOf(source) }))
  const [form, setForm] = useState<HttpForm>(initial.form)
  const [limits, setLimits] = useState<Limits>(initial.limits)
  const [secret, setSecret] = useState('')
  const [replacing, setReplacing] = useState(false)
  const [failure, setFailure] = useState('')
  const [missing, setMissing] = useState('')
  const failureRef = useRef<HTMLDivElement>(null)

  const need = credentialNeed(source, form)
  const typed = form.auth !== 'none' && (need.mustType || replacing) && secret !== ''
  const connChanged = JSON.stringify(form) !== JSON.stringify(initial.form) || typed
  const limitsChanged = JSON.stringify(limits) !== JSON.stringify(initial.limits)
  const dirty = connChanged || limitsChanged
  const changedSections = [connChanged && 'Connection', limitsChanged && 'Limits'].filter(Boolean) as string[]
  const changedKey = changedSections.join(',')
  // The server refuses a save that would send the stored credential elsewhere, so Save waits for it.
  const waiting = need.mustType && !secret

  useEffect(() => {
    onDirty(changedKey ? changedKey.split(',') : [])
  }, [changedKey, onDirty])
  useEffect(() => {
    if (failure) failureRef.current?.focus()
  }, [failure])

  async function save() {
    setFailure('')
    setMissing('')
    const lacks = connChanged ? missingOf(form) : []
    if (lacks.length) {
      setMissing(`Add ${listWords(lacks.map((m) => m.word))} first.`)
      document.getElementById(`${ids}-${lacks[0].field}`)?.focus()
      return
    }
    if (connChanged && headersWrong(form)) {
      setMissing('Fix the fixed headers first.')
      document.querySelector<HTMLElement>(`[aria-describedby^="${ids}-h"]`)?.focus()
      return
    }
    const wrong = limitWrong(limits, initial.limits)
    if (wrong) {
      setMissing(wrong.words)
      document.getElementById(`${ids}-${wrong.field}`)?.focus()
      return
    }
    const body: ConnectorSourceInput = {}
    if (connChanged) {
      body.config = configOf(form) as unknown as ConnectorSourceInput['config']
      if (typed) body.secret = secret
    }
    const i = initial.limits
    if (JSON.stringify(limits.cacheDefault) !== JSON.stringify(i.cacheDefault)) body.cacheDefault = `${limits.cacheDefault.n}${limits.cacheDefault.unit}`
    if (JSON.stringify(limits.cacheMin) !== JSON.stringify(i.cacheMin)) body.cacheMin = `${limits.cacheMin.n}${limits.cacheMin.unit}`
    if (limits.mb !== i.mb) body.maxBytes = Math.round(Number(limits.mb) * MB)
    if (limits.timeout !== i.timeout) body.timeout = `${Number(limits.timeout)}s`
    if (limits.calls !== i.calls) body.maxConcurrent = Number(limits.calls)
    try {
      // The sources are read again before this resolves, so the page hands back what was saved.
      await update.mutateAsync({ id: source.id, body })
      onSaved()
    } catch (e) {
      setFailure(detailOf(e as Error))
    }
  }

  const shown = tab === 'connection' || tab === 'limits'
  return (
    <>
      {tab === 'connection' && (
        <div className="max-w-2xl">
          <HttpFields ids={ids} source={source} label={source.name} form={form} onChange={setForm} secret={secret} onSecret={setSecret} replacing={replacing} onReplacing={setReplacing} />
        </div>
      )}
      {tab === 'limits' && (
        <div className="max-w-2xl space-y-4">
          <div className="grid gap-4 min-[640px]:grid-cols-2">
            <DurationField id={`${ids}-cacheDefault`} label="Default cache time" hint="Used when a call sets no time." value={limits.cacheDefault} onChange={(v) => setLimits((l) => ({ ...l, cacheDefault: v }))} />
            <DurationField id={`${ids}-cacheMin`} label="Minimum cache time" hint="A call that asks for less gets this." value={limits.cacheMin} onChange={(v) => setLimits((l) => ({ ...l, cacheMin: v }))} />
          </div>
          {seconds(limits.cacheDefault) < seconds(limits.cacheMin) && <FieldError id={`${ids}-cache`}>The default can't be shorter than the minimum.</FieldError>}
          <div className="grid gap-4 min-[640px]:grid-cols-2">
            <NumberField id={`${ids}-mb`} label="Size per answer" unit="MB" hint="At most 50 MB. A larger answer fails." value={limits.mb} onChange={(v) => setLimits((l) => ({ ...l, mb: v }))} />
            <NumberField id={`${ids}-timeout`} label="Timeout" unit="seconds" hint="At most 5 minutes." value={limits.timeout} onChange={(v) => setLimits((l) => ({ ...l, timeout: v }))} />
            <NumberField id={`${ids}-calls`} label="Calls at once" hint="At most 32." value={limits.calls} onChange={(v) => setLimits((l) => ({ ...l, calls: v }))} />
          </div>
        </div>
      )}
      {/* One Save for both tabs. While something is unsaved it shows on every tab of the source. */}
      {(shown || dirty) && (
        <div className="mt-6 max-w-2xl space-y-2 border-t border-line pt-4">
          {missing && <FieldError id={`${ids}-missing`}>{missing}</FieldError>}
          {failure && (
            <div ref={failureRef} tabIndex={-1} role="alert" className="outline-none">
              <Note tone="danger">
                <p>{failure}</p>
              </Note>
            </div>
          )}
          <div className="flex flex-wrap items-center justify-end gap-2">
            <p role="status" className="mr-auto text-label text-text-muted empty:hidden">
              {waiting && tab !== 'connection' ? `Type the ${credentialWord(form.auth)} again on Connection to save.` : dirty ? `Unsaved changes to ${listWords(changedSections)}.` : ''}
            </p>
            {dirty && (
              <Button variant="secondary" disabled={update.isPending} onClick={onDiscard}>
                Discard
              </Button>
            )}
            <Button loading={update.isPending} disabled={!dirty || waiting} onClick={() => void save()}>
              Save
            </Button>
          </div>
        </div>
      )}
    </>
  )
}
