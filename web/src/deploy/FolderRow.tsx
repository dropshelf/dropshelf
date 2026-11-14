import { Folder, FolderArchive } from 'lucide-react'
import { useEffect, useRef } from 'react'
import type { Pending } from '../hooks/useDeploy'
import { folderName } from '../lib/checks'
import { formatBytes, formatCount } from '../lib/format'
import Button from '../components/ui/Button'
import { cn } from '../components/ui/cn'

/**
 * FolderRow is the first row of the deploy dialog: what landed, in the reader's words, or the one
 * check that stops it with its one way forward. A failed check is an alert and takes the focus to
 * its button, so the way on is under the reader's hands at once.
 */
export default function FolderRow({ pending, onUseRoot, onChooseAnother }: { pending: Pending; onUseRoot: () => void; onChooseAnother: () => void }) {
  const { collection: c, check } = pending
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (check) button.current?.focus()
  }, [check])
  const name = folderName(c)
  const Icon = c.kind === 'zip' ? FolderArchive : Folder
  const size = c.kind === 'zip' ? formatBytes(c.file.size) : `${formatCount(c.files.length, 'file')}, ${formatBytes(c.totalBytes)}`
  return (
    <div className={cn('flex items-start gap-3 rounded-card border p-3', check ? 'border-danger-line bg-danger-soft' : 'bg-subtle')}>
      <Icon aria-hidden="true" className={cn('mt-0.5 size-5 shrink-0', check ? 'text-danger' : 'text-brand')} />
      <div className="min-w-0 flex-1 space-y-2 text-sm">
        <p>
          <b className="font-semibold">{name}</b>
          <span className="text-muted-foreground"> · {size}</span>
        </p>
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
