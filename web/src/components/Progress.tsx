import type { Phase } from '../hooks/useDeployFlow'
import { formatCount } from '../lib/format'
import Button from './ui/Button'

/**
 * percentOf is the one piece of arithmetic on this screen, and both of its inputs come from
 * somewhere else: a worker counting entries and an upload reporting bytes. A total of zero, a total
 * that is not a number and a count past the total all have to leave a bar between 0 and 100 rather
 * than a NaN width or a bar out of its own track.
 */
function percentOf(done: number, total: number): number {
  if (!(total > 0)) return 0
  return Math.max(0, Math.min(100, Math.floor((done / total) * 100)))
}

/**
 * Progress is spec 11's three phases: Zipping with a count, Uploading with a percentage, Publishing
 * while the deploy is polled. Cancel is rendered for the first two, and only when the caller has
 * something to cancel with, because once the server has answered 202 it owns the deploy and there is
 * no call that takes it back.
 */
export default function Progress({ phase, onCancel }: { phase: Phase; onCancel?: () => void }) {
  let text: string
  // null is the indeterminate bar: publishing has no number to report, so it says so rather than
  // standing at a percentage it invented.
  let percent: number | null = null
  if (phase.name === 'zipping') {
    text = `Zipping ${phase.done} of ${formatCount(phase.total, 'file')}`
    percent = percentOf(phase.done, phase.total)
  } else if (phase.name === 'uploading') {
    percent = percentOf(phase.sent, phase.total)
    text = `Uploading ${percent}%`
  } else if (phase.name === 'publishing') {
    text = 'Publishing'
  } else {
    return null
  }
  const cancellable = phase.name === 'zipping' || phase.name === 'uploading'
  return (
    <div className="space-y-3 rounded-xl border border-gray-200 bg-white p-6">
      <p role="status" className="font-medium">{text}</p>
      <div role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={percent ?? undefined} aria-label={text} className="h-2 overflow-hidden rounded bg-gray-200">
        <div className={`h-full bg-brand transition-all ${percent === null ? 'w-1/3 animate-pulse' : ''}`} style={percent === null ? undefined : { width: `${percent}%` }} />
      </div>
      {cancellable && onCancel && <Button variant="secondary" onClick={onCancel}>Cancel</Button>}
    </div>
  )
}
