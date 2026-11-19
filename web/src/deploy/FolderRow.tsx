import { Check, Folder, FolderArchive } from 'lucide-react'
import { useEffect, useRef } from 'react'
import type { Pending } from '../hooks/useDeploy'
import { folderName } from '../lib/checks'
import { formatBytes, formatCount } from '../lib/format'
import Button from '../components/ui/Button'
import { cn } from '../components/ui/cn'

/**
 * FolderRow is the first row of the deploy dialog: what landed, in the reader's words, or the one
 * check that stops it with its one way forward. A failed check is an alert and takes the focus to
 * its button, so the way on is under the reader's hands at once. At rest it is the design system's
 * muted box (1.39.0): the folder on a raised tile, its name, the file count and size, and the check
 * that passed, "index.html at the top", in green.
 */
export default function FolderRow({ pending, onUseRoot, onChooseAnother }: { pending: Pending; onUseRoot: () => void; onChooseAnother: () => void }) {
  const { collection: c, check } = pending
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (check) button.current?.focus()
  }, [check])
  const name = folderName(c)
  const Icon = c.kind === 'zip' ? FolderArchive : Folder
  const size = c.kind === 'zip' ? formatBytes(c.file.size) : `${formatCount(c.files.length, 'file')} · ${formatBytes(c.totalBytes)}`
  return (
    <div className={cn('flex items-start gap-3 rounded-card p-3', check ? 'border border-danger-line bg-danger-soft' : 'bg-muted')}>
      <span aria-hidden="true" className={cn('grid size-9 shrink-0 place-items-center rounded-md bg-card shadow-sm [&_svg]:size-[18px]', check ? 'text-danger' : 'text-brand')}>
        <Icon />
      </span>
      <div className="min-w-0 flex-1 space-y-2 text-sm">
        <div className="flex items-center gap-3">
          <p className="min-w-0 flex-1">
            <b className="block truncate font-semibold">{name}</b>
            <span className="block text-xs text-muted-foreground">{size}</span>
          </p>
          {!check && c.kind !== 'zip' && (
            <span className="inline-flex shrink-0 items-center gap-1 text-xs whitespace-nowrap text-success">
              <Check aria-hidden="true" className="size-3.5" />
              index.html at the top
            </span>
          )}
        </div>
        {check && (
          <>
            <p role="alert" className="text-danger">
              {check.message}
            </p>
            <Button ref={button} variant="outline" size="sm" onClick={check.action.kind === 'use-root' ? onUseRoot : onChooseAnother}>
              {check.action.label}
            </Button>
          </>
        )}
      </div>
    </div>
  )
}
