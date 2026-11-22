import type { LiveMoved } from '../../api/client'
import { useUser } from '../../api/queries'
import { relative } from '../../lib/expiry'
import Button from '../ui/Button'
import Dialog from '../ui/Dialog'

/** shown is how many changed paths the dialog names before "and N more". */
const shown = 5

function changedLine(r: LiveMoved): string {
  if (r.rootGone) return 'The version this one was started from is no longer kept, so its changes cannot be listed.'
  const paths = r.changed.map((c) => c.path)
  if (paths.length === 0) return 'No files changed.'
  const head = paths.slice(0, shown).join(', ')
  return `These files changed: ${head}${paths.length > shown ? ` and ${paths.length - shown} more` : ''}`
}

/**
 * LiveMovedDialog is what a refused publish shows (design 2026-11-11 sections 6.6 and 6.9): who
 * published since this version was started, when, their note, and which files changed. Open shows
 * that version; Publish anyway replaces it on purpose.
 */
export default function LiveMovedDialog({ refusal, onOpenLive, onPublishAnyway, onCancel, publishing = false }: {
  refusal: LiveMoved
  onOpenLive: () => void
  onPublishAnyway: () => void
  onCancel: () => void
  publishing?: boolean
}) {
  const by = useUser(refusal.live.by)
  const who = by.data?.name || by.data?.email || 'Someone'
  const when = relative(new Date(), new Date(refusal.live.at))
  return (
    <Dialog
      title="Something was published since"
      description={`Publishing this version now would replace v${refusal.live.version} and its changes.`}
      open
      onOpenChange={(o) => { if (!o) onCancel() }}
    >
      <p>
        {who} published v{refusal.live.version} {when}
        {refusal.live.note ? `: ${refusal.live.note.replace(/[.!?]$/, '')}` : ''}.
      </p>
      <p>{changedLine(refusal)}</p>
      <div className="flex flex-wrap justify-end gap-2">
        <Button variant="secondary" onClick={onCancel}>Cancel</Button>
        <Button variant="secondary" onClick={onOpenLive}>Open v{refusal.live.version}</Button>
        <Button variant="danger" onClick={onPublishAnyway} loading={publishing}>Publish anyway</Button>
      </div>
    </Dialog>
  )
}
