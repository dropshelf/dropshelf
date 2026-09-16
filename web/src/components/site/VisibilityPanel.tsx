import { useId, useState, type FormEvent } from 'react'
import { detailOf } from '../../api/client'
import { useAddViewer, useRemoveViewer, useUpdateSite, useViewers } from '../../api/queries'
import type { Site, Visibility } from '../../api/types'
import Button from '../ui/Button'

const words: Record<Visibility, string> = {
  public: 'Public: every member can open it',
  restricted: 'Restricted: only the people below, you and admins',
  private: 'Private: only you and admins',
}

/**
 * VisibilityPanel is the selector and, when the site is restricted, the list of invited addresses
 * with an add form and a remove per row. The list is read only while it matters, which is what
 * keeps a public site's page from asking for viewers nobody can act on.
 *
 * The address is sent as it was typed. Folding it to lower case is the server's decision, and doing
 * it here as well would only hide the moment the two rules disagree.
 */
export default function VisibilityPanel({ site }: { site: Site }) {
  const id = useId()
  const update = useUpdateSite(site.slug)
  const viewers = useViewers(site.slug, site.visibility === 'restricted')
  const add = useAddViewer(site.slug)
  const remove = useRemoveViewer(site.slug)
  const [email, setEmail] = useState('')

  function submit(e: FormEvent) {
    e.preventDefault()
    const v = email.trim()
    if (!v) return
    add.mutate(v, { onSuccess: () => setEmail('') })
  }

  return (
    <section aria-labelledby={`${id}-heading`} className="space-y-3">
      <h2 id={`${id}-heading`} className="text-lg font-semibold">Who can see it</h2>
      <div>
        <label htmlFor={`${id}-visibility`} className="text-sm font-medium">Visibility</label>
        <select id={`${id}-visibility`} value={site.visibility} disabled={update.isPending} onChange={(e) => update.mutate({ visibility: e.target.value as Visibility })} className="mt-1 block rounded border border-gray-300 px-2 py-1 text-sm">
          {(Object.keys(words) as Visibility[]).map((v) => <option key={v} value={v}>{words[v]}</option>)}
        </select>
        {update.isError && <p role="alert" className="mt-1 text-sm text-red">{detailOf(update.error)}</p>}
      </div>
      {site.visibility === 'restricted' && (
        <div className="space-y-2">
          <form onSubmit={submit} className="flex flex-wrap items-end gap-2">
            <div className="text-sm">
              <label htmlFor={`${id}-invite`} className="font-medium">Invite by email</label>
              <input id={`${id}-invite`} type="email" value={email} onChange={(e) => setEmail(e.target.value)} className="mt-1 block w-64 rounded border border-gray-300 px-2 py-1" />
            </div>
            <Button type="submit" disabled={add.isPending}>Add viewer</Button>
          </form>
          {add.isError && <p role="alert" className="text-sm text-red">{detailOf(add.error)}</p>}
          {remove.isError && <p role="alert" className="text-sm text-red">{detailOf(remove.error)}</p>}
          {viewers.isPending && <p role="status" className="text-sm text-muted">Loading viewers</p>}
          {viewers.isError && <p role="alert" className="text-sm text-red">The invited people could not be read. {detailOf(viewers.error)}</p>}
          {viewers.isSuccess && viewers.data.items.length === 0 && <p className="text-sm text-muted">Nobody has been invited yet, so only you and admins can open it.</p>}
          <ul className="space-y-1 text-sm">
            {(viewers.data?.items ?? []).map((v) => (
              <li key={v.email} className="flex items-center gap-2">
                <span>{v.email}</span>
                {v.user === null && <span className="text-xs text-muted">(has not signed in yet)</span>}
                {/* Named with the address: a list of ten otherwise announces ten buttons called
                    Remove with nothing to tell them apart. */}
                <button type="button" aria-label={`Remove ${v.email}`} className="text-xs text-red underline" onClick={() => remove.mutate(v.email)}>Remove</button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </section>
  )
}
