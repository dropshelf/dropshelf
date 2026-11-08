import { Eye, Radio } from 'lucide-react'
import type { ReactNode } from 'react'
import { detailOf } from '../../api/client'
import { usePublishVersion, useDropVersions } from '../../api/queries'
import type { Version } from '../../api/types'
import { formatBytes, formatCount } from '../../lib/format'
import { relative } from '../../lib/expiry'
import Badge from '../ui/Badge'
import Button from '../ui/Button'

// Where the upload came from, in words the reader knows: a browser session is the dashboard, a
// token is the API, which is what the CLI uses, and a token request from the instance's MCP server
// is an agent. clientSource in internal/api/events.go picks: the principal's kind separates web from
// the other two, and on a token request the MCP server's client header separates mcp from api.
const sourceWord: Record<Version['source'], string> = { web: 'Dashboard', api: 'API', mcp: 'Agent' }

/** stateOf is the version's state in words, with the badge tone that goes with it. */
function stateOf(v: Version): { word: string; tone: 'neutral' | 'warning' | 'danger' | 'success' } {
  if (v.live) return { word: 'Published', tone: 'success' }
  if (v.purged) return { word: 'No longer available', tone: 'neutral' }
  switch (v.status) {
    case 'ready': return { word: 'Draft', tone: 'warning' }
    case 'superseded': return { word: 'Previous', tone: 'neutral' }
    case 'pending': return { word: 'Uploading', tone: 'neutral' }
    case 'failed': return { word: 'Failed', tone: 'danger' }
    default: return { word: v.status, tone: 'neutral' }
  }
}

/**
 * VersionList is every deploy of one drop, newest first, as the compact rows of the viewer's Settings
 * (design/components/drop-viewer.md, Settings 4): the number and its state on line 1, when, who, from
 * where and how big on line 2, and the actions at the end, so it fits the 320 to 380px panel without
 * scrolling sideways. A manager can preview any version that still has its files and publish one;
 * everyone else reads. Preview opens that version's own address in a new tab. The drop's own address is never touched by it and always serves the live
 * version, so there is nothing to switch off afterwards.
 *
 * The preview address is the server's own, printed as it arrived. It is never assembled here from
 * the drop address and a deploy id: the server is the only side that knows which versions still have
 * objects behind them, and whether an address can be built for one at all, and it says so by leaving
 * previewUrl off the ones it cannot, which is why a version without one is offered no preview
 * control at all.
 *
 * The preview link is gated on canManage because internal/serve gates the address the same way: it
 * answers a non-manager with its unknown-address page, so a link offered to anyone else would lead
 * to a 404 that looks like the drop has gone.
 */
export default function VersionList({
  slug,
  canManage,
  keepHistory,
  onPreview,
  onNewVersion,
  outcome,
}: {
  slug: string
  canManage: boolean
  keepHistory: number
  /** onPreview shows the version in the viewer's own stage instead of a new tab. */
  onPreview?: (v: Version) => void
  /** onNewVersion opens the folder picker for a new version of this drop. */
  onNewVersion?: () => void
  /** outcome is this session's upload outcome card, shown above the table. */
  outcome?: ReactNode
}) {
  const versions = useDropVersions(slug)
  const publish = usePublishVersion(slug)
  const items = versions.data?.items ?? []
  return (
    <section aria-labelledby="versions-heading" className="space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="versions-heading" className="text-base font-semibold">
          Versions
        </h2>
        {onNewVersion && (
          <Button variant="outline" size="sm" onClick={onNewVersion}>
            New version…
          </Button>
        )}
      </div>
      {outcome}
      <p className="text-sm text-muted-foreground">
        {keepHistory === 0
          ? 'Only the published version is kept on this instance, so there is no older one to go back to.'
          : `Besides the published one, the newest ${keepHistory} ${keepHistory === 1 ? 'version is' : 'versions are'} kept.`}{' '}
        Preview opens a version at its own address; this drop's address always shows the published one.
      </p>
      {versions.isPending && <p role="status" className="text-sm text-muted-foreground">Loading versions</p>}
      {versions.isError && <p role="alert" className="text-sm text-danger">The versions could not be loaded. {detailOf(versions.error)}</p>}
      {publish.isError && <p role="alert" className="text-sm text-danger">{detailOf(publish.error)}</p>}
      {items.length > 0 && (
        <ul aria-label="Versions" className="divide-y rounded-md border bg-card">
          {items.map((v) => {
            const state = stateOf(v)
            return (
              <li key={v.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-3 py-2.5">
                <div className="min-w-0 flex-1">
                  <p className="flex items-center gap-2">
                    <span className="font-mono text-label font-semibold">{`v${v.version}`}</span>
                    <Badge tone={state.tone}>{state.word}</Badge>
                  </p>
                  <p className="mt-0.5 text-xs text-muted-foreground">
                    {relative(new Date(), new Date(v.createdAt))} · {v.createdBy.name || v.createdBy.email} · {sourceWord[v.source]} · {formatCount(v.fileCount, 'file')}, {formatBytes(v.totalBytes)}
                  </p>
                  {v.status === 'failed' && v.error && <p className="mt-0.5 text-xs text-danger">{v.error}</p>}
                </div>
                {/* Every action names its version: a history of ten rows otherwise announces ten
                    buttons called Publish with nothing to tell them apart. It names it by the
                    number, which is the label beside it and in the address, and not by the id,
                    which announced a 26-character ULID to a screen reader. */}
                <div className="flex items-center gap-1.5">
                  {canManage && v.previewUrl && (
                    <a
                      href={v.previewUrl}
                      target="_blank"
                      rel="noopener noreferrer"
                      aria-label={`Preview version v${v.version}`}
                      onClick={(e) => {
                        if (onPreview) {
                          e.preventDefault()
                          onPreview(v)
                        }
                      }}
                      className="inline-flex h-7 items-center gap-1.5 rounded-sm border border-input bg-card px-2.5 text-label font-medium hover:bg-subtle focus-ring [&_svg]:size-3.5"
                    >
                      <Eye aria-hidden="true" />
                      Preview
                    </a>
                  )}
                  {/* A waiting draft gets the filled button; going back to a previous version is the outline one. */}
                  {canManage && !v.live && !v.purged && (v.status === 'ready' || v.status === 'superseded') && (
                    <Button variant={v.status === 'ready' ? 'primary' : 'outline'} size="sm" aria-label={`Publish version v${v.version}`} disabled={publish.isPending} onClick={() => publish.mutate(v.id)}>
                      <Radio aria-hidden="true" />
                      Publish
                    </Button>
                  )}
                </div>
              </li>
            )
          })}
        </ul>
      )}
    </section>
  )
}
