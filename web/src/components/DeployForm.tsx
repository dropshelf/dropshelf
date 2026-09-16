import { useEffect, useId, useState } from 'react'
import { useSlugAvailability } from '../api/queries'
import type { Instance, Visibility } from '../api/types'
import type { Collection } from '../lib/collect'
import { formatBytes, formatCount } from '../lib/format'
import { SLUG_RULE, slugShape } from '../lib/slug'
import Button from './ui/Button'
import RetentionSelector from './RetentionSelector'
import Suggestions from './Suggestions'

export type DeployRequest = { slug: string; retention: string; visibility: Visibility; publish: boolean }

type Props = {
  collection: Collection
  instance: Instance
  initialSlug?: string
  lockedSlug?: string
  onDeploy: (req: DeployRequest) => void
  onDiscard: () => void
}

function useDebounced<T>(value: T, ms: number): T {
  const [v, setV] = useState(value)
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms)
    return () => clearTimeout(t)
  }, [value, ms])
  return v
}

/**
 * blocker names the one thing that stops this deploy, or null. It is the client-side echo of the
 * server's own refusals, and a courtesy rather than a rule: it exists so that nobody spends a minute
 * zipping and uploading something the server was always going to refuse, and the server stays the
 * authority, answering with a problem document either way.
 *
 * An empty collection is the case worth naming: the collector's prepare drops the noise a folder drop
 * carries, so a drop of nothing but .DS_Store or a .git directory arrives here with no files at all,
 * and internal/deploy refuses an archive with no entries.
 *
 * A zip is checked against maxZipBytes alone, because what is inside it is unknown until the server
 * opens it; a folder is checked against the uncompressed limits, because the zip this dashboard
 * builds from it is never larger than its contents.
 */
function blocker(c: Collection, limits: Instance['limits']): string | null {
  if (c.kind === 'zip') {
    if (c.file.size === 0) return 'That zip is empty, so there is nothing to deploy.'
    if (c.file.size > limits.maxZipBytes) return `This zip is ${formatBytes(c.file.size)}; the limit is ${formatBytes(limits.maxZipBytes)}.`
    return null
  }
  if (c.files.length === 0) {
    return 'There is nothing to deploy: that folder is empty, or holds only files dropshelf leaves out, such as .DS_Store, Thumbs.db, .git and node_modules.'
  }
  if (c.files.length > limits.maxFiles) return `This drop has ${formatCount(c.files.length, 'file')}; the limit is ${limits.maxFiles} files per deploy.`
  if (c.totalBytes > limits.maxTotalBytes) return `These files total ${formatBytes(c.totalBytes)}; the limit is ${formatBytes(limits.maxTotalBytes)}.`
  const big = c.files.find((f) => f.file.size > limits.maxFileBytes)
  if (big) return `${big.path} is ${formatBytes(big.file.size)}; the per-file limit is ${formatBytes(limits.maxFileBytes)}.`
  return null
}

type Note = { text: string; tone: 'ok' | 'bad' | 'muted' }

const tones = { ok: 'text-green-700', bad: 'text-red', muted: 'text-muted' }

/**
 * DeployForm is what a drop turns into (spec 11): what is about to be published, a name with a live
 * availability indicator, how long the site should live, and Deploy. With lockedSlug it is the update
 * form for a site that already exists, where the name is fixed and the retention policy is not asked
 * for again.
 *
 * initialSlug is the name a previous attempt asked for, and it is what a form the reader has come
 * back to starts from. An empty field is a request for a generated name, so a form that came back
 * empty after an upload whose answer was never read turned a second attempt into a second site. It
 * is a starting value and not a lock: when the name turns out to belong to somebody else, editing it
 * is the way on, and the availability indicator answers about whatever is in the field.
 */
export default function DeployForm({ collection, instance, initialSlug, lockedSlug, onDeploy, onDiscard }: Props) {
  const id = useId()
  const [slug, setSlug] = useState(initialSlug ?? '')
  const [retention, setRetention] = useState(instance.retention.default)
  // Both start at the server's own defaults, so a form nobody touches asks for what omitting the two
  // query parameters would have asked for. The update form does not ask about visibility, because a
  // site's visibility belongs to the site and is changed on its own page; the request still carries
  // this default, and Update drops it rather than sending a choice nobody made.
  const [visibility, setVisibility] = useState<Visibility>('public')
  const [publish, setPublish] = useState(true)

  // One derived flag, so that an update and a deploy cannot disagree about which form this is.
  const locked = lockedSlug ?? null
  const shape = slugShape(slug)
  const debounced = useDebounced(slug, 300)
  // settled says the field has stopped changing. Until it has, the answer in hand is about a name
  // the reader has already edited past, and showing it would be worse than saying nothing.
  const settled = debounced === slug
  const check = useSlugAvailability(debounced, locked === null && settled && slugShape(debounced) === 'ok')
  const blocked = blocker(collection, instance.limits)

  let note: Note | null = null
  if (locked === null && shape === 'invalid') note = { text: SLUG_RULE, tone: 'bad' }
  else if (locked === null && shape === 'ok') {
    if (!settled || check.isPending) note = { text: 'Checking that name', tone: 'muted' }
    // A check that could not be made is not a refusal. The server decides on a name in the end, so
    // an unreachable availability endpoint must not be the thing that stops a deploy.
    else if (check.isError) note = { text: 'That name could not be checked, so the server may still refuse it.', tone: 'muted' }
    else if (check.data?.available) note = { text: 'Available', tone: 'ok' }
    else if (check.data?.reason === 'taken') note = { text: 'Already in use by another site.', tone: 'bad' }
    else if (check.data?.reason === 'reserved') note = { text: 'This name is reserved on this instance.', tone: 'bad' }
    else note = { text: 'This name is not valid.', tone: 'bad' }
  }

  const nameOk = locked !== null || shape === 'empty' || (shape === 'ok' && settled && (check.isError || (check.data?.available ?? false)))
  const canDeploy = blocked === null && nameOk

  return (
    <form
      className="space-y-5 rounded-xl border border-gray-200 bg-white p-6"
      onSubmit={(e) => {
        e.preventDefault()
        // The guard is here as well as on the button because a form submits on Enter in any field.
        if (canDeploy) onDeploy({ slug: locked ?? slug, retention: locked === null ? retention : '', visibility, publish })
      }}
    >
      <div className="flex items-baseline justify-between gap-4">
        <p className="text-sm text-muted">
          {collection.kind === 'zip' ? (
            <>
              <span className="text-ink">{collection.file.name}</span>, {formatBytes(collection.file.size)}, uploaded as it is
            </>
          ) : (
            <>
              <span className="text-ink">{formatCount(collection.files.length, 'file')}</span>, {formatBytes(collection.totalBytes)}
            </>
          )}
        </p>
        {/* The affordance next to the summary, which is where a wrong folder is noticed. It does the
            same as Cancel below, which is the form's own way out. */}
        <button type="button" className="shrink-0 text-sm text-brand underline" onClick={onDiscard}>Choose something else</button>
      </div>

      {collection.kind === 'files' && collection.files.length > 0 && !collection.hasIndex && (
        <p role="status" aria-label="Warning" className="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber">
          There is no index.html at the top level, so the site's root will answer 404. Pages under other paths still work.
        </p>
      )}
      {blocked && <p role="alert" className="rounded-md border border-red-200 bg-red-50 px-3 py-2 text-sm text-red">{blocked}</p>}

      {locked !== null ? (
        <div className="text-sm">
          <p>
            Updating <span className="font-medium text-ink">{locked}</span>.
          </p>
          <p className="text-muted">Retention stays unchanged and the expiry clock restarts from this deploy.</p>
        </div>
      ) : (
        <>
          <div>
            <label htmlFor={`${id}-slug`} className="text-sm font-medium">Site name</label>
            <div className="mt-1 flex items-center gap-2">
              <input
                id={`${id}-slug`}
                value={slug}
                onChange={(e) => setSlug(e.target.value.trim())}
                aria-describedby={`${id}-hint ${id}-note`}
                aria-invalid={note?.tone === 'bad'}
                className="w-64 rounded border border-gray-300 px-2 py-1 font-mono"
                placeholder="lunch-votes"
                autoComplete="off"
                spellCheck={false}
              />
              <span className="text-muted">.{instance.baseDomain}</span>
            </div>
            <p id={`${id}-hint`} className="mt-1 text-sm text-muted">Leave this empty and the server picks a name.</p>
            {/* Always rendered so the live region is in the page before its text changes, and the
                tone is never the only signal: the sentence itself says what the answer is. */}
            <p id={`${id}-note`} aria-live="polite" className={`min-h-5 text-sm ${note ? tones[note.tone] : ''}`}>
              {note?.text ?? ''}
            </p>
            {/* Only under a taken name, and only once the field has settled: the alternatives are
                built from the name that was asked about, so offering the previous name's while this
                one is still being checked would fill the field with the wrong thing. A reserved name
                gets none, because a number on the end does not make a reserved word free. */}
            {check.data?.reason === 'taken' && settled && <Suggestions suggestions={check.data.suggestions ?? []} onPick={setSlug} />}
          </div>
          <RetentionSelector value={retention} onChange={setRetention} rules={instance.retention} idPrefix={id} />
          <div>
            <label htmlFor={`${id}-visibility`} className="text-sm font-medium">Visibility</label>
            <select id={`${id}-visibility`} value={visibility} onChange={(e) => setVisibility(e.target.value as Visibility)} className="mt-1 block rounded border border-gray-300 px-2 py-1 text-sm">
              <option value="public">Public: every member can open it</option>
              <option value="restricted">Restricted: only people you add</option>
              <option value="private">Private: only you and admins</option>
            </select>
          </div>
        </>
      )}

      <label className="flex items-center gap-2 text-sm">
        <input type="checkbox" checked={publish} onChange={(e) => setPublish(e.target.checked)} />
        Publish now. Unticked, this upload is kept as a draft you can preview and publish from the site page.
      </label>

      <div className="flex gap-2">
        <Button type="submit" disabled={!canDeploy}>{locked !== null ? 'Update' : 'Deploy'}</Button>
        <Button variant="secondary" onClick={onDiscard}>Cancel</Button>
      </div>
    </form>
  )
}
