import { FolderUp } from 'lucide-react'
import type { Instance } from '../api/types'
import Button from '../components/ui/Button'
import { cn } from '../components/ui/cn'
import { useFolderDrop } from '../hooks/useFolderDrop'
import { formatLimit } from '../lib/format'
import { storageShort, type Meter } from '../lib/usage'

/**
 * DropBar is the 96px bar under the title on Your drops, and the first thing on Home, which shows no
 * title (design/components/drop-zone.md, design system 1.15.0): "Drop a folder here, or Choose
 * folder" centred, with the rule on a line of its own under it. While a folder is dragged
 * over the page it turns solid and says "Drop to put it online". At the drop limit, or with storage
 * full, it becomes the message with one way forward. It is a section, not a button: the whole page
 * is the target, and the button is the button. Hidden on phones, which get "Choose a zip" instead.
 */
export default function DropBar({ instance, usage, onChoose, onManage }: { instance: Instance; usage: { drops: Meter; storage: Meter }; onChoose: () => void; onManage: () => void }) {
  const { dragging } = useFolderDrop()
  const full = usage.drops.level === 'danger' ? `${usage.drops.used} of ${usage.drops.limit} drops. Delete one to drop another.` : usage.storage.level === 'danger' ? `Storage is full, ${storageShort(usage.storage)}.` : null
  return (
    <section
      aria-label="New drop"
      className={cn(
        'mb-4 hidden min-h-24 flex-col items-center justify-center gap-1.5 rounded-card border-[1.5px] p-4 text-center transition-colors duration-[120ms] sm:flex',
        dragging ? 'border-solid border-ring bg-accent-soft' : full ? 'border-solid border-warning-line bg-warning-soft' : 'border-dashed border-input bg-card',
      )}
    >
      <div className="flex flex-wrap items-center justify-center gap-x-3 gap-y-2">
        <FolderUp aria-hidden="true" className={cn('size-5 shrink-0', full ? 'text-warning' : 'text-brand')} />
        {full ? (
          <>
            <p className="text-sm font-medium">{full}</p>
            <Button variant="outline" size="sm" onClick={onManage}>
              Choose what to delete
            </Button>
          </>
        ) : dragging ? (
          <p className="text-sm font-semibold text-brand-strong">Drop to put it online</p>
        ) : (
          <p className="flex flex-wrap items-center gap-2 text-sm font-medium">
            Drop a folder here, or
            <Button variant="outline" size="sm" onClick={onChoose}>
              Choose folder
            </Button>
          </p>
        )}
      </div>
      {!full && !dragging && <p className="max-w-full truncate text-xs text-muted-foreground">index.html at the top · up to {formatLimit(instance.limits.maxZipBytes)}</p>}
    </section>
  )
}
