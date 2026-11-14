import { useEffect, useId, useState } from 'react'
import type { Instance, Visibility } from '../api/types'
import RetentionSelector from '../components/RetentionSelector'
import Suggestions from '../components/Suggestions'
import Button from '../components/ui/Button'
import Dialog from '../components/ui/Dialog'
import { Input } from '../components/ui/Input'
import { RadioChip, RadioGroup } from '../components/ui/RadioGroup'
import { cn } from '../components/ui/cn'
import type { Pending, PutRequest } from '../hooks/useDeploy'
import { slugTones, useSlugCheck } from '../hooks/useSlugCheck'
import { useStored } from '../hooks/useStored'
import { suggestedName } from '../lib/checks'
import { strippedRoot } from '../lib/collect'
import { DESCRIPTION_LIMIT, NAME_LIMIT, pageMeta } from '../lib/page'
import { keepLabel } from '../lib/retention'
import FolderRow from './FolderRow'


/**
 * DeployDialog is "Put a folder online" (design/components/drop-zone.md): the folder row, the name
 * prefilled from the folder with the live availability check and the free names under a taken one,
 * and one line of remembered defaults, "Keep for 1 month · Public", with Change revealing the two
 * controls. Enter puts it online. An empty name asks the server to pick one.
 */
export default function DeployDialog({
  pending,
  instance,
  initialSlug,
  refusal,
  onPut,
  onDiscard,
  onUseRoot,
  onChooseAnother,
}: {
  pending: Pending
  instance: Instance
  initialSlug?: string
  /** refusal is the server's sentence for the last attempt, shown under the name, where the way on is. */
  refusal?: string
  onPut: (req: PutRequest) => void
  onDiscard: () => void
  onUseRoot: () => void
  onChooseAnother: () => void
}) {
  const id = useId()
  const [slug, setSlug] = useState(() => initialSlug ?? suggestedName(pending.collection))
  const [retention, setRetention] = useStored<string>('od.deploy.retention', instance.retention.default)
  const [visibility, setVisibility] = useStored<Visibility>('od.deploy.visibility', 'public', { read: (r) => (r === '"public"' ? 'public' : r === '"restricted"' ? 'restricted' : r === '"private"' ? 'private' : undefined), write: (v) => JSON.stringify(v) })
  const [change, setChange] = useState(false)
  // A Private remembered from when the instance allowed it falls back to Restricted while it does not.
  const allowPrivate = instance.visibility?.allowPrivate ?? false
  const shownVisibility: Visibility = visibility === 'private' && !allowPrivate ? 'restricted' : visibility
  // Name and Description, optional, behind Change: prefilled from the folder's index.html once it
  // has been read. A field a person touched is theirs from then on; an untouched empty field is not
  // sent at all, so the server takes the page's (design 2026-10-18 section 2).
  const [name, setName] = useState('')
  const [description, setDescription] = useState('')
  const [touched, setTouched] = useState({ name: false, description: false })
  useEffect(() => {
    let on = true
    void pageOf(pending.collection).then((m) => {
      if (!on || !m) return
      setName((v) => (v === '' ? m.title : v))
      setDescription((v) => (v === '' ? m.description : v))
    })
    return () => {
      on = false
    }
  }, [pending.collection])

  const { shape, note, ok: slugOk, suggestions } = useSlugCheck(slug)
  const nameOk = shape === 'empty' || slugOk
  const canPut = pending.check === null && nameOk
  const version = pending.forSlug
  // The remembered retention has to be one the instance still offers.
  const keep = instance.retention.presets.includes(retention) || retention === 'forever' || /^\d+d$/.test(retention) ? retention : instance.retention.default

  function submit(e: React.FormEvent) {
    e.preventDefault()
    // The name goes with the create for free, prefilled or typed. The description is a second
    // request, so an untouched prefill is left to the server, which fills the same words from the
    // same page; one the person edited or cleared is sent.
    if (canPut) onPut({ slug, retention: keep, visibility: shownVisibility, name: touched.name || name !== '' ? name : undefined, description: touched.description ? description : undefined })
  }

  // A new version never asks for a name: the dialog is only its folder row, with the one check and
  // its one way forward. It starts the moment the check clears, so Put it online is not offered.
  if (version) {
    return (
      <Dialog
        open
        onOpenChange={(o) => {
          if (!o) onDiscard()
        }}
        title={`New version of ${version}`}
        description="It will wait as a draft until you publish it."
        footer={
          <Button variant="outline" onClick={onDiscard}>
            Cancel
          </Button>
        }
      >
        <FolderRow pending={pending} onUseRoot={onUseRoot} onChooseAnother={onChooseAnother} />
      </Dialog>
    )
  }

  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o) onDiscard()
      }}
      title="Put a folder online"
      footer={
        <>
          <Button variant="outline" onClick={onDiscard}>
            Cancel
          </Button>
          <Button type="submit" form={`${id}-form`} disabled={!canPut}>
            Put it online
          </Button>
        </>
      }
    >
      <form id={`${id}-form`} onSubmit={submit} className="space-y-4">
        <FolderRow pending={pending} onUseRoot={onUseRoot} onChooseAnother={onChooseAnother} />
        <div>
          <label htmlFor={`${id}-slug`} className="block text-sm font-medium">
            Address
          </label>
          <div className="mt-1 flex items-center gap-2">
            <Input
              id={`${id}-slug`}
              value={slug}
              onChange={(e) => setSlug(e.target.value.trim().toLowerCase())}
              aria-describedby={`${id}-hint ${id}-note`}
              invalid={note?.tone === 'bad'}
              className="w-64 font-mono"
              placeholder="lunch-votes"
              autoComplete="off"
              spellCheck={false}
            />
            <span className="text-sm text-muted-foreground">.{instance.baseDomain}</span>
          </div>
          <p id={`${id}-hint`} className="mt-1 text-xs text-muted-foreground">
            Leave this empty and the server picks an address.
          </p>
          {/* Always rendered so the live region is in the page before its text changes, and the tone
              is never the only signal: the sentence itself says what the answer is. */}
          <p id={`${id}-note`} aria-live="polite" className={cn('min-h-5 text-sm', note ? slugTones[note.tone] : '')}>
            {note?.text ?? ''}
          </p>
          {suggestions && <Suggestions suggestions={suggestions} onPick={setSlug} />}
          {refusal && (
            <p role="alert" className="mt-2 rounded-card border border-danger-line bg-danger-soft px-3 py-2 text-sm text-danger">
              {refusal}
            </p>
          )}
        </div>
        {change ? (
          <div className="space-y-4 rounded-card border bg-subtle p-3">
            <RetentionSelector value={keep} onChange={setRetention} rules={instance.retention} idPrefix={id} legend="Keep for" />
            <fieldset className="space-y-2">
              <legend className="text-sm font-medium">Who can see it</legend>
              <RadioGroup label="Who can see it" value={shownVisibility} onValueChange={(v) => setVisibility(v as Visibility)}>
                <RadioChip value="public">Public</RadioChip>
                <RadioChip value="restricted">Restricted</RadioChip>
                {allowPrivate && <RadioChip value="private">Private</RadioChip>}
              </RadioGroup>
              <p className="text-xs text-muted-foreground">{shownVisibility === 'public' ? 'Every member can open it.' : shownVisibility === 'restricted' ? 'Only people you add can open it.' : 'Only you and admins can open it.'}</p>
            </fieldset>
            <div>
              <label htmlFor={`${id}-name`} className="block text-sm font-medium">
                Name
              </label>
              <Input
                id={`${id}-name`}
                value={name}
                maxLength={NAME_LIMIT}
                onChange={(e) => {
                  setName(e.target.value)
                  setTouched((t) => ({ ...t, name: true }))
                }}
                aria-describedby={`${id}-name-hint`}
                className="mt-1 w-full"
                autoComplete="off"
              />
              <p id={`${id}-name-hint`} className="mt-1 text-xs text-muted-foreground">
                Optional. From the page's title until you change it; the address stays the same.
              </p>
            </div>
            <div>
              <label htmlFor={`${id}-description`} className="block text-sm font-medium">
                Description
              </label>
              <textarea
                id={`${id}-description`}
                value={description}
                maxLength={DESCRIPTION_LIMIT}
                rows={2}
                onChange={(e) => {
                  setDescription(e.target.value)
                  setTouched((t) => ({ ...t, description: true }))
                }}
                className="mt-1 block w-full rounded-md border border-input bg-card px-3 py-2 text-sm placeholder:text-muted-foreground hover:border-input-hover outline-none focus:border-ring"
              />
            </div>
          </div>
        ) : (
          <p className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
            <span>
              Keep for <b className="font-semibold text-foreground">{keepLabel(keep)}</b> · <b className="font-semibold text-foreground">{shownVisibility === 'public' ? 'Public' : shownVisibility === 'restricted' ? 'Restricted' : 'Private'}</b>
            </span>
            <button type="button" onClick={() => setChange(true)} className="rounded-sm font-semibold text-brand underline underline-offset-[3px] focus-ring">
              Change
            </button>
          </p>
        )}
      </form>
    </Dialog>
  )
}

/**
 * pageOf reads the collection's root index.html, the one the server will read, for the prefills: the
 * first 64 KB decoded strictly, so a page that is not UTF-8 prefills nothing rather than replacement
 * characters, which the server would never store.
 */
async function pageOf(c: Pending['collection']): Promise<{ title: string; description: string } | null> {
  if (c.kind !== 'files' || !c.hasIndex) return null
  const root = strippedRoot(c.files.map((f) => f.path))
  const path = root === '' ? 'index.html' : `${root}/index.html`
  const index = c.files.find((f) => f.path === path)
  if (!index) return null
  try {
    const bytes = new Uint8Array(await index.file.slice(0, 64 * 1024).arrayBuffer())
    return pageMeta(new TextDecoder('utf-8', { fatal: true }).decode(trimPartialRune(bytes)))
  } catch {
    return null
  }
}

/** trimPartialRune drops an incomplete multi-byte sequence a 64 KB cut may have left at the end. */
function trimPartialRune(b: Uint8Array): Uint8Array {
  let end = b.length
  for (let i = 1; i <= 3 && end - i >= 0; i++) {
    const byte = b[end - i]
    if ((byte & 0xc0) !== 0x80) {
      const need = byte >= 0xf0 ? 4 : byte >= 0xe0 ? 3 : byte >= 0xc0 ? 2 : 1
      return need > i ? b.subarray(0, end - i) : b
    }
  }
  return b
}
