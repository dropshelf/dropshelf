import { FileArchive, Folder, FolderCheck } from 'lucide-react'
import { useEffect, useRef } from 'react'
import type { Pending } from '../hooks/useDeploy'
import { folderName } from '../lib/checks'
import { formatBytes, formatCount } from '../lib/format'
import Button from '../components/ui/Button'
import { cn } from '../components/ui/cn'

/**
 * FolderRow is the first row of New drop: what landed, in the reader's words, or the one check that
 * stops it with its one way forward. A failed check is an alert and takes the focus to its button,
 * so the way on is under the reader's hands at once. At rest it is the design's compact folder row
 * (design-system.html, Dialog; the prototype's .folder-row): the folder on a raised tile, its name,
 * the file count, the size and the check that passed, and Change to pick another folder.
 */
export default function FolderRow({ pending, onUseRoot, onChooseAnother }: { pending: Pending; onUseRoot: () => void; onChooseAnother: () => void }) {
  const { collection: c, check } = pending
  const button = useRef<HTMLButtonElement>(null)
  useEffect(() => {
    if (check) button.current?.focus()
  }, [check])
  // No folder yet: the dialog shows its choose well instead of this row.
  if (!c) return null
  const name = folderName(c)
  const Icon = check ? Folder : c.kind === 'zip' ? FileArchive : FolderCheck
  const meta = c.kind === 'zip' ? formatBytes(c.file.size) : `${formatCount(c.files.length, 'file')} · ${formatBytes(c.totalBytes)}${check ? '' : ' · index.html at the top'}`
  return (
    <div className={cn('flex gap-3 rounded-card py-2.5 pr-2.5 pl-3', check ? 'items-start bg-danger-soft' : 'items-center bg-accent-soft')}>
      <span aria-hidden="true" className={cn('grid size-9 shrink-0 place-items-center rounded-md bg-surface shadow-e1 [&_svg]:size-[18px]', check ? 'text-danger' : 'text-accent-text')}>
        <Icon />
      </span>
      <div className="grid min-w-0 flex-1 gap-2">
        <p className="grid min-w-0">
          <b className="truncate font-mono text-label font-semibold">
            {name}
            {c.kind !== 'zip' && '/'}
          </b>
          <span className="truncate text-xs text-text-muted">{meta}</span>
        </p>
        {check && (
          <>
            <p role="alert" className="text-label text-danger">
              {check.message}
            </p>
            <Button ref={button} variant="secondary" size="sm" onClick={check.action.kind === 'use-root' ? onUseRoot : onChooseAnother} className="justify-self-start">
              {check.action.label}
            </Button>
          </>
        )}
      </div>
      {!check && (
        <Button variant="ghost" size="sm" onClick={onChooseAnother}>
          Change
        </Button>
      )}
    </div>
  )
}
