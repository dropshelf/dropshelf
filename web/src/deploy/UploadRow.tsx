import { useDeploy } from '../hooks/useDeploy'
import { cn } from '../components/ui/cn'

/**
 * UploadRow is the upload in flight for this drop, shown above the viewer's Versions: "v6 ·
 * uploading · 43%" with the bar and a Cancel while the archive is still in the browser's hands;
 * "Publishing" with no Cancel once the server has it (design 2026-10-18 section 8). One cancel,
 * three doors: the placeholder card, the card's badge, and this row.
 */
export default function UploadRow({ next }: { next: number }) {
  const d = useDeploy()
  const p = d.phase
  if (p.name !== 'zipping' && p.name !== 'uploading' && p.name !== 'publishing') return null
  const percent = p.name === 'uploading' && p.total > 0 ? Math.round((p.sent / p.total) * 100) : p.name === 'zipping' && p.total > 0 ? Math.round((p.done / p.total) * 100) : null
  const words = p.name === 'zipping' ? 'zipping' : p.name === 'uploading' ? 'uploading' : 'publishing'
  return (
    <div role="status" aria-label={`Version ${next}, ${words}`} className="space-y-2 rounded-card bg-sunken px-3 py-2 text-label">
      <div className="flex items-center justify-between gap-3">
        <span className="font-mono text-label">
          v{next} · {words}
          {percent !== null && ` · ${percent}%`}
        </span>
        {d.canCancel && p.name !== 'publishing' && (
          <button type="button" aria-label="Cancel upload" onClick={d.cancel} className="rounded-sm text-xs font-medium text-accent-text hover:underline focus-ring">
            Cancel
          </button>
        )}
      </div>
      <div aria-hidden="true" className="h-1 overflow-hidden rounded-full bg-line-strong">
        <div className={cn('h-full rounded-full bg-accent', percent === null && 'w-1/3 animate-pulse motion-reduce:animate-none')} style={percent === null ? undefined : { width: `${percent}%` }} />
      </div>
    </div>
  )
}
