import type { Deploy, Site } from '../api/types'
import { formatBytes, formatCount } from '../lib/format'
import Button from './ui/Button'
import CopyButton from './ui/CopyButton'

/**
 * ResultCard is spec 11's result: the full URL, Open in a new tab, Copy, the warnings this deploy
 * collected, and Deploy another. The URL is on screen as text as well as inside the link, so a
 * browser that refuses the clipboard still leaves the reader something to select.
 */
export default function ResultCard({ site, deploy, warnings, onAgain }: { site: Site; deploy: Deploy; warnings: string[]; onAgain: () => void }) {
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
        <CopyButton text={site.url} label="Copy URL" />
        <Button variant="secondary" onClick={onAgain}>Deploy another</Button>
      </div>
    </div>
  )
}
