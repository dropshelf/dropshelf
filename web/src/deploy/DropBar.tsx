import { FolderUp } from 'lucide-react'
import type { Instance } from '../api/types'
import Button from '../components/ui/Button'
import { cn } from '../components/ui/cn'
import { useFolderDrop } from '../hooks/useFolderDrop'
import { formatLimit } from '../lib/format'
import { storageShort, type Meter } from '../lib/usage'

/**
 * DropBar is the bar at the top of My drops and of Home, neither of which shows a visible title
 * (design/components/drop-zone.md, design system 1.36.0). One line: "Drop a folder here, or Choose
 * folder" on the left, the rule on the right; where the two do not fit, the rule wraps under the
 * first, left-aligned. While a folder is dragged over the page it turns solid and says "Drop to put
 * it online". At the drop limit, or with storage full, it becomes the message with one way forward.
 * It is a section, not a button: the whole page is the target, and the button is the button. Hidden
 * on phones, which get "Choose a zip" instead.
 */
export default function DropBar({ instance, usage, onChoose, onManage }: { instance: Instance; usage: { drops: Meter; storage: Meter }; onChoose: () => void; onManage: () => void }) {
  const { dragging } = useFolderDrop()
  const full = usage.drops.level === 'danger' ? `${usage.drops.used} of ${usage.drops.limit} drops. Delete one to drop another.` : usage.storage.level === 'danger' ? `Storage is full, ${storageShort(usage.storage)}.` : null
  return (
    <section
      aria-label="New drop"
      className={cn(
        'mb-4 hidden min-h-14 flex-wrap items-center justify-between gap-x-6 gap-y-1.5 rounded-card px-4 py-2.5 transition-colors duration-[120ms] sm:flex',
        // A drop zone is drawn dashed until a folder is over the page; with the budget spent it is a
        // callout, a soft fill with no border.
        dragging ? 'border-[1.5px] border-solid border-accent bg-accent-soft' : full ? 'bg-warning-soft' : 'border-[1.5px] border-dashed border-line-strong bg-surface',
      )}
    >
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
        <FolderUp aria-hidden="true" className={cn('size-5 shrink-0', full ? 'text-warning' : 'text-accent-text')} />
        {full ? (
          <>
            <p className="text-label font-medium">{full}</p>
            <Button variant="secondary" size="sm" onClick={onManage}>
              Choose what to delete
            </Button>
          </>
        ) : dragging ? (
          <p className="text-label font-semibold text-accent-text">Drop to put it online</p>
        ) : (
          <p className="flex flex-wrap items-center gap-2 text-label font-medium">
            Drop a folder here, or
            <Button size="sm" onClick={onChoose}>
              Choose folder
            </Button>
          </p>
        )}
      </div>
      {!full && !dragging && <p className="min-w-0 truncate text-xs text-text-muted">index.html at the top · up to {formatLimit(instance.limits.maxZipBytes)}</p>}
    </section>
  )
}
