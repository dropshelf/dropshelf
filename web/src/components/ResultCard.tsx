import { useEffect, useState } from 'react'
import type { Deploy, Site } from '../api/types'
import { formatBytes, formatCount } from '../lib/format'
import Button from './ui/Button'

type Copied = 'no' | 'yes' | 'failed'

const labels: Record<Copied, string> = { no: 'Copy URL', yes: 'Copied', failed: 'Copy did not work' }

/**
 * ResultCard is spec 11's result: the full URL, Open in a new tab, Copy, the warnings this deploy
 * collected, and Deploy another. The URL is on screen as text as well as inside the link, so a
 * browser that refuses the clipboard still leaves the reader something to select.
 */
export default function ResultCard({ site, deploy, warnings, onAgain }: { site: Site; deploy: Deploy; warnings: string[]; onAgain: () => void }) {
  const [copied, setCopied] = useState<Copied>('no')

  // The label goes back on its own. The timer is cleared when the card goes away, so a result the
  // reader has already moved on from cannot set state, and a second copy restarts the two seconds
  // rather than inheriting what is left of the first.
  useEffect(() => {
    if (copied === 'no') return
    const timer = setTimeout(() => setCopied('no'), 2000)
    return () => clearTimeout(timer)
  }, [copied])

  async function copy() {
    try {
      await navigator.clipboard.writeText(site.url)
      setCopied('yes')
    } catch {
      // The Clipboard API is missing outside a secure context and a browser may refuse the write, so
      // the button says so instead of leaving a click that did nothing.
      setCopied('failed')
    }
  }

  return (
    <div className="space-y-3 rounded-xl border border-green-200 bg-green-50 p-6">
      <p className="text-sm text-green-800">Live</p>
      <p className="break-all font-mono text-lg">{site.url}</p>
      <p className="text-sm text-muted">{formatCount(deploy.fileCount, 'file')}, {formatBytes(deploy.totalBytes)}</p>
      {warnings.map((w) => (
        <p key={w} role="status" aria-label="Warning" className="rounded-md border border-amber-200 bg-amber-50 px-3 py-2 text-sm text-amber">{w}</p>
      ))}
      <div className="flex flex-wrap items-center gap-2">
        <a href={site.url} target="_blank" rel="noopener noreferrer" className="rounded-md bg-brand px-3 py-1.5 text-sm font-medium text-white">Open in a new tab</a>
        <Button variant="secondary" onClick={() => void copy()}>{labels[copied]}</Button>
        <Button variant="secondary" onClick={onAgain}>Deploy another</Button>
      </div>
    </div>
  )
}
