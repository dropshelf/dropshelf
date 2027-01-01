import { useEffect, useId, useRef, useState } from 'react'
import { useNavigate } from 'react-router'
import { ApiError, detailOf } from '../../api/client'
import { useCreateSource } from '../../api/connectors'
import type { ConnectorSourceInput } from '../../api/types'
import { listWords, sourcePath } from '../../lib/connectors'
import Button from '../ui/Button'
import { Input } from '../ui/Input'
import Overlay from '../ui/Overlay'
import { FieldError, Note } from './bits'
import { Field } from './DatabaseForm'
import { aCredential, configOf, credentialNeed, emptyForm, headersWrong, missingOf, type HttpForm } from '../../lib/httpForm'
import HttpFields from './HttpFields'

const NAME = /^[a-z0-9][a-z0-9_-]{0,63}$/

/**
 * HttpAddPanel adds a source that is an API, in its window over the Sources list
 * (/admin/connectors/new-http): a name, and the connection HttpFields asks for. Added, the source
 * opens at its Grants tab, since nobody may call it until a grant says so.
 */
export default function HttpAddPanel() {
  const navigate = useNavigate()
  const create = useCreateSource()
  const ids = useId()
  const [name, setName] = useState('')
  const [form, setForm] = useState<HttpForm>(emptyForm)
  const [secret, setSecret] = useState('')
  const [nameError, setNameError] = useState('')
  const [missing, setMissing] = useState('')
  const [failure, setFailure] = useState('')
  const [asking, setAsking] = useState(false)
  const nameRef = useRef<HTMLInputElement>(null)
  const keepRef = useRef<HTMLButtonElement>(null)
  const failureRef = useRef<HTMLDivElement>(null)
  // leaving is set when Add source hands over to the new source's page, which takes the focus.
  const leaving = useRef(false)
  const dirty = name !== '' || secret !== '' || JSON.stringify(form) !== JSON.stringify(emptyForm)

  useEffect(() => {
    if (asking) keepRef.current?.focus()
  }, [asking])
  useEffect(() => {
    if (failure) failureRef.current?.focus()
  }, [failure])

  const close = () => navigate('/admin/connectors')
  const requestClose = () => {
    // The source is on its way: there is nothing left to close without, so the window stays until
    // the answer opens the new source or says why not.
    if (create.isPending) return
    if (asking) setAsking(false)
    else if (dirty) setAsking(true)
    else close()
  }

  async function save() {
    setNameError('')
    setMissing('')
    setFailure('')
    if (!NAME.test(name)) {
      setNameError(name ? 'Use lowercase letters, digits, - and _, starting with a letter or digit.' : 'Name the source first.')
      nameRef.current?.focus()
      return
    }
    const missing = missingOf(form)
    if (credentialNeed(null, form).mustType && !secret) missing.push({ word: aCredential(form.auth), field: 'secret' })
    if (missing.length) {
      setMissing(`Add ${listWords(missing.map((m) => m.word))} first.`)
      document.getElementById(`${ids}-${missing[0].field}`)?.focus()
      return
    }
    if (headersWrong(form)) {
      setMissing('Fix the fixed headers first.')
      document.querySelector<HTMLElement>(`[aria-describedby^="${ids}-h"]`)?.focus()
      return
    }
    const body: ConnectorSourceInput = { name, driver: 'http', config: configOf(form) as unknown as ConnectorSourceInput['config'] }
    if (form.auth !== 'none') body.secret = secret
    try {
      await create.mutateAsync(body)
      leaving.current = true
      // The next step for a new API is its first grant.
      navigate(sourcePath(name, 'grants'), { state: { added: name } })
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        setNameError(`A source called ${name} already exists.`)
        nameRef.current?.focus()
      } else setFailure(detailOf(e as Error))
    }
  }

  return (
    <Overlay
      title="Add HTTP API"
      onRequestClose={requestClose}
      onOpenAutoFocus={(e) => {
        e.preventDefault()
        nameRef.current?.focus()
      }}
      onCloseAutoFocus={(e) => {
        if (leaving.current) e.preventDefault()
      }}
      returnFocus={() => document.querySelector<HTMLElement>('[data-add-source]')}
      footer={
        <div className="space-y-2">
          {missing && <FieldError id={`${ids}-missing`}>{missing}</FieldError>}
          {failure && (
            <div ref={failureRef} tabIndex={-1} role="alert" className="outline-none">
              <Note tone="danger">
                <p>{failure}</p>
              </Note>
            </div>
          )}
          {asking ? (
            <div className="flex flex-wrap items-center justify-end gap-2">
              <p className="mr-auto text-label">Close without saving? {name ? `${name} is not added.` : 'This source is not added.'}</p>
              <Button variant="secondary" onClick={close}>
                Close without saving
              </Button>
              <Button ref={keepRef} onClick={() => setAsking(false)}>
                Keep editing
              </Button>
            </div>
          ) : (
            <div className="flex justify-end gap-2 max-[640px]:flex-col-reverse">
              <Button variant="secondary" disabled={create.isPending} onClick={requestClose}>
                Cancel
              </Button>
              <Button loading={create.isPending} onClick={() => void save()}>
                Add source
              </Button>
            </div>
          )}
        </div>
      }
    >
      <div className="space-y-4">
        <Field id={`${ids}-name`} label="Name" hint="Lowercase letters, digits, - and _. It cannot be changed later." error={nameError}>
          <Input ref={nameRef} id={`${ids}-name`} aria-describedby={nameError ? `${ids}-name-error` : undefined} className="w-full font-mono" value={name} invalid={!!nameError} onChange={(e) => setName(e.target.value)} autoComplete="off" />
        </Field>
        <HttpFields ids={ids} source={null} label={name} form={form} onChange={setForm} secret={secret} onSecret={setSecret} replacing onReplacing={() => {}} />
      </div>
    </Overlay>
  )
}
