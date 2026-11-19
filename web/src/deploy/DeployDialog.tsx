import { ChevronRight, CircleAlert, CircleCheck } from 'lucide-react'
import { useEffect, useId, useState } from 'react'
import type { Instance, Visibility } from '../api/types'
import Suggestions from '../components/Suggestions'
import Button from '../components/ui/Button'
import Dialog from '../components/ui/Dialog'
import { Input } from '../components/ui/Input'
import { cn } from '../components/ui/cn'
import type { Pending, PutRequest } from '../hooks/useDeploy'
import { slugTones, useSlugCheck } from '../hooks/useSlugCheck'
import { useStored } from '../hooks/useStored'
import { suggestedName } from '../lib/checks'
import { strippedRoot } from '../lib/collect'
import { DESCRIPTION_LIMIT, NAME_LIMIT, pageMeta } from '../lib/page'
import { daysOf, daysUntil, endDay, isoDay, keepLabel } from '../lib/retention'
import FolderRow from './FolderRow'
import InviteField, { EMAIL, type Invites } from './InviteField'


const DAY = 86_400_000

// One segment of the design system's compact track, as in the viewer's Stays online and Who can view
// (1.30.0): 30px in a 34px track, the chosen one raised on the card surface. A real radio, so the
// arrow keys move between them.
const segment =
  'inline-flex h-[30px] min-w-0 flex-1 cursor-pointer items-center justify-center rounded-inner px-1.5 text-label font-medium whitespace-nowrap text-muted-foreground transition-colors duration-[120ms] hover:text-foreground has-[:checked]:bg-card has-[:checked]:font-semibold has-[:checked]:text-foreground has-[:checked]:shadow-sm has-[:focus-visible]:outline-2 has-[:focus-visible]:outline-offset-2 has-[:focus-visible]:outline-ring motion-reduce:transition-none dark:has-[:checked]:bg-pressed'

const visWords: Record<Visibility, [string, string]> = {
  private: ['Private', 'Only you and admins can open it.'],
  restricted: ['Restricted', 'Only people you add can open it.'],
  public: ['Public', 'Every member can open it.'],
}

function Track({ label, name, value, options, onChange }: { label: string; name: string; value: string; options: { value: string; label: string }[]; onChange: (v: string) => void }) {
  return (
    <div role="radiogroup" aria-labelledby={label} className="flex gap-0.5 rounded-md border bg-muted p-0.5">
      {options.map((o) => (
        <label key={o.value} className={segment}>
          <input type="radio" name={name} value={o.value} checked={value === o.value} onChange={() => onChange(o.value)} className="sr-only" />
          {o.label}
        </label>
      ))}
    </div>
  )
}

/**
 * DeployDialog is "Publish a folder" (design/components/drop-zone.md, 1.39.0, the publish dialog
 * exploration's A): the folder row; the address as one field with its suffix and one status line
 * under it, prefilled from the folder with the live availability check and the free names under a
 * taken one; Stays online and Who can view as the viewer's segmented tracks, each remembered, with
 * the real end on Stays online's heading row, and under Restricted the people to add, by email; and
 * the name and description folded. Publish is the
 * one filled button, Cancel beside it, and Publish as draft on the left uploads v1 without making it
 * live. Enter publishes. An empty address asks the server to pick one.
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

  const [more, setMore] = useState(false)
  // People to add under Restricted, sent once the drop exists; not remembered between drops.
  const [invites, setInvites] = useState<Invites>({ emails: [], role: 'viewer' })
  // Custom chosen on a length that is also a preset (30 days) stays Custom until a preset is chosen.
  const [pickCustom, setPickCustom] = useState(false)
  const now = new Date()
  const { shape, note, ok: slugOk, suggestions } = useSlugCheck(slug)
  const nameOk = shape === 'empty' || slugOk
  const inviting = shownVisibility === 'restricted' && invites.emails.length > 0
  const invitesOk = !inviting || invites.emails.every((e) => EMAIL.test(e))
  const canPut = pending.check === null && nameOk && invitesOk
  const version = pending.forSlug
  // The remembered retention has to be one the instance still offers.
  const keep = instance.retention.presets.includes(retention) || (retention === 'forever' && instance.retention.allowForever) || /^\d+d$/.test(retention) ? retention : instance.retention.default
  // Custom is any length that is not a preset: its day is a date field under the track, bounded by maxCustom.
  const custom = pickCustom || (keep !== 'forever' && !instance.retention.presets.includes(keep))
  const maxDays = daysOf(instance.retention.maxCustom)
  const keepOptions = [
    ...instance.retention.presets.map((v) => ({ value: v, label: keepLabel(v) })),
    ...(instance.retention.allowForever ? [{ value: 'forever', label: 'Forever' }] : []),
    { value: 'custom', label: 'Custom' },
  ]
  const until = keep === 'forever' ? 'Until you delete it' : `Until ${endDay(new Date(now.getTime() + daysOf(keep) * DAY), now)}`
  const visOptions = (allowPrivate ? (['private', 'restricted', 'public'] as const) : (['restricted', 'public'] as const)).map((v) => ({ value: v, label: visWords[v][0] }))

  // The name goes with the create for free, prefilled or typed. The description is a second request,
  // so an untouched prefill is left to the server, which fills the same words from the same page; one
  // the person edited or cleared is sent. publish false uploads v1 as a draft.
  function put(publish: boolean) {
    if (canPut) onPut({ slug, retention: keep, visibility: shownVisibility, name: touched.name || name !== '' ? name : undefined, description: touched.description ? description : undefined, publish, ...(inviting ? { invites } : {}) })
  }
  function submit(e: React.FormEvent) {
    e.preventDefault()
    put(true)
  }

  // A new version never asks for a name: the dialog is only its folder row, with the one check and
  // its one way forward. It starts the moment the check clears, so Publish is not offered.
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

  const bad = note?.tone === 'bad'
  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o) onDiscard()
      }}
      title="Publish a folder"
      footer={
        <>
          {/* A draft is v1 uploaded and not live; the card then reads Draft v1 and Publish waits in Versions. */}
          <Button variant="ghost" onClick={() => put(false)} disabled={!canPut} className="-ml-3 mr-auto" title="Upload it without making it live; publish it later from Versions">
            Publish as draft
          </Button>
          <Button variant="outline" onClick={onDiscard}>
            Cancel
          </Button>
          <Button type="submit" form={`${id}-form`} disabled={!canPut}>
            Publish
          </Button>
        </>
      }
    >
      <form id={`${id}-form`} onSubmit={submit} className="space-y-5">
        <FolderRow pending={pending} onUseRoot={onUseRoot} onChooseAnother={onChooseAnother} />
        <div>
          <label htmlFor={`${id}-slug`} className="mb-2 block text-label font-semibold">
            Address
          </label>
          {/* One field with its suffix inside it, the way the viewer's header field reads the address. */}
          <div className={cn('flex h-9 items-center overflow-hidden rounded-md border bg-card focus-within:border-ring', bad ? 'border-danger' : 'border-input hover:border-input-hover')}>
            <input
              id={`${id}-slug`}
              value={slug}
              onChange={(e) => setSlug(e.target.value.trim().toLowerCase())}
              // Enter publishes from the address, as it did when it was the form's only field; the
              // Publish button sits in the footer, outside the form's own markup.
              onKeyDown={(e) => {
                if (e.key === 'Enter') {
                  e.preventDefault()
                  put(true)
                }
              }}
              aria-describedby={`${id}-note`}
              aria-invalid={bad || undefined}
              className="h-full min-w-0 flex-1 bg-transparent pr-1 pl-3 font-mono text-sm font-medium outline-none placeholder:font-normal placeholder:text-muted-foreground"
              placeholder="any-name"
              autoComplete="off"
              spellCheck={false}
            />
            <span className="pr-3 font-mono text-sm whitespace-nowrap text-muted-foreground">.{instance.baseDomain}</span>
            {slugOk && shape !== 'empty' && <CircleCheck aria-hidden="true" className="mr-2.5 size-4 shrink-0 text-success" />}
            {bad && <CircleAlert aria-hidden="true" className="mr-2.5 size-4 shrink-0 text-danger" />}
          </div>
          {/* Always rendered so the live region is in the page before its text changes, and the tone
              is never the only signal: the sentence itself says what the answer is. */}
          <p id={`${id}-note`} aria-live="polite" className={cn('mt-1.5 min-h-4 text-xs', note ? slugTones[note.tone] : 'text-muted-foreground')}>
            {note?.text ?? (shape === 'empty' ? 'Empty picks an address for you.' : '')}
          </p>
          {suggestions && <Suggestions suggestions={suggestions} onPick={setSlug} />}
          {refusal && (
            <p role="alert" className="mt-2 rounded-card border border-danger-line bg-danger-soft px-3 py-2 text-sm text-danger">
              {refusal}
            </p>
          )}
        </div>
        <div>
          <p className="mb-2 flex items-baseline justify-between gap-2 text-label">
            <span id={`${id}-keep`} className="font-semibold">
              Stays online
            </span>
            <span className="text-muted-foreground tabular-nums">{until}</span>
          </p>
          <Track
            label={`${id}-keep`}
            name={`${id}-keep-r`}
            value={custom ? 'custom' : keep}
            options={keepOptions}
            onChange={(v) => {
              setPickCustom(v === 'custom')
              if (v !== 'custom') setRetention(v)
              else if (keep === 'forever') setRetention(`${Math.min(maxDays, daysOf(instance.retention.default) || 30)}d`)
            }}
          />
          {custom && (
            <div className="mt-2 flex items-center gap-2">
              <label htmlFor={`${id}-day`} className="shrink-0 text-label text-muted-foreground">
                Online until
              </label>
              <input
                id={`${id}-day`}
                type="date"
                value={isoDay(new Date(now.getTime() + daysOf(keep) * DAY))}
                min={isoDay(new Date(now.getTime() + DAY))}
                max={isoDay(new Date(now.getTime() + maxDays * DAY))}
                onChange={(e) => {
                  const d = e.target.value ? daysUntil(e.target.value, now) : NaN
                  if (Number.isFinite(d) && d >= 1 && d <= maxDays) setRetention(`${d}d`)
                }}
                className="h-8 min-w-0 flex-1 rounded-md border border-input bg-card px-2 text-label hover:border-input-hover outline-none focus:border-ring"
              />
            </div>
          )}
        </div>
        <div>
          <p id={`${id}-vis`} className="mb-2 text-label font-semibold">
            Who can view
          </p>
          <Track label={`${id}-vis`} name={`${id}-vis-r`} value={shownVisibility} options={visOptions} onChange={(v) => setVisibility(v as Visibility)} />
          <p className="mt-1.5 text-xs text-muted-foreground">{visWords[shownVisibility][1]}</p>
          {/* Restricted asks who, here, so the people can open it as soon as it is online. */}
          {shownVisibility === 'restricted' && <InviteField id={`${id}-invite`} value={invites} onChange={setInvites} />}
        </div>
        <div className="border-t pt-4">
          <button type="button" aria-expanded={more} aria-controls={`${id}-more`} onClick={() => setMore(!more)} className="flex w-full items-center gap-2 rounded-sm text-left text-label font-semibold focus-ring">
            <ChevronRight aria-hidden="true" className={cn('size-4 text-muted-foreground transition-transform duration-[160ms] motion-reduce:transition-none', more && 'rotate-90')} />
            Name and description
            <span className="font-normal text-muted-foreground">· optional</span>
          </button>
          {more && (
            <div id={`${id}-more`} className="mt-3 space-y-3">
              <div>
                <label htmlFor={`${id}-name`} className="mb-1.5 block text-xs font-semibold text-muted-foreground">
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
                  className="w-full"
                  autoComplete="off"
                />
                <p id={`${id}-name-hint`} className="mt-1 text-xs text-muted-foreground">
                  From the page's title until you change it; the address stays the same.
                </p>
              </div>
              <div>
                <label htmlFor={`${id}-description`} className="mb-1.5 block text-xs font-semibold text-muted-foreground">
                  Description
                </label>
                <textarea
                  id={`${id}-description`}
                  value={description}
                  maxLength={DESCRIPTION_LIMIT}
                  rows={2}
                  placeholder="What this drop is for"
                  onChange={(e) => {
                    setDescription(e.target.value)
                    setTouched((t) => ({ ...t, description: true }))
                  }}
                  className="block w-full rounded-md border border-input bg-card px-3 py-2 text-sm placeholder:text-muted-foreground hover:border-input-hover outline-none focus:border-ring"
                />
              </div>
            </div>
          )}
        </div>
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
