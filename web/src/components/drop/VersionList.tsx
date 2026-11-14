import { ChevronRight, Plus } from 'lucide-react'
import { useId, type ReactNode } from 'react'
import { detailOf } from '../../api/client'
import { useDropVersions } from '../../api/queries'
import { usePublishWithDialog } from './usePublishWithDialog'
import type { Version } from '../../api/types'
import { agoCompact } from '../../lib/expiry'
import { formatBytes, formatCount, titleCountName } from '../../lib/format'
import Badge from '../ui/Badge'
import Button from '../ui/Button'
import { cn } from '../ui/cn'
import TitleCount from '../ui/TitleCount'
import Tooltip from '../ui/Tooltip'

// Where the upload came from, in words the reader knows: a browser session is the dashboard, a
// token is the API, which is what the CLI uses, and a token request from the instance's MCP server
// is an agent. clientSource in internal/api/events.go picks: the principal's kind separates web from
// the other two, and on a token request the MCP server's client header separates mcp from api. The
// drops `dropshelf-server demo install` made are demo.
const sourceWord: Record<Version['source'], string> = { web: 'Dashboard', api: 'API', mcp: 'Agent', demo: 'Demo' }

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
 * (design/components/drop-viewer.md, Settings 4), folded under its heading ("Versions | 5", a
 * disclosure) until it is opened; New version is the plus beside it. Each row has the number and its
 * state on line 1, the compact time, who, from where and how big on line 2, and Preview and Publish in
 * words at the end, so it fits the 320 to 380px panel without scrolling sideways. A manager can preview any version that still has its files and publish one;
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
/** keptLine says what the history keeps: published versions and drafts are counted apart. */
function keptLine(history: number, drafts: number): string {
  const parts = [history > 0 && `the last ${history} published before it`, drafts > 0 && `the newest ${formatCount(drafts, 'draft')}`].filter(Boolean)
  return parts.length === 0 ? 'Only the published version is kept.' : `The published version is kept, with ${parts.join(' and ')}.`
}

export default function VersionList({
  slug,
  liveUrl,
  canManage,
  keepHistory,
  keepDrafts,
  onPreview,
  onNewVersion,
  outcome,
  open,
  onOpenChange,
}: {
  slug: string
  /** liveUrl is the drop's own address, which always serves the live version. */
  liveUrl: string
  canManage: boolean
  keepHistory: number
  /** keepDrafts is how many drafts the drop keeps, counted apart from its published versions. */
  keepDrafts: number
  /** onPreview shows the version in the viewer's own stage instead of a new tab. */
  onPreview?: (v: Version) => void
  /** onNewVersion opens the folder picker for a new version of this drop. */
  onNewVersion?: () => void
  /** outcome is this session's upload outcome card, shown above the table, folded or not. */
  outcome?: ReactNode
  /** open is whether the list is unfolded; the caller keeps it so arriving at the versions can open them. */
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const id = useId()
  const versions = useDropVersions(slug)
  const items = versions.data?.items ?? []
  // Open in a refused publish goes to the drop's own address, which serves whatever is live now;
  // the list's live row may predate the publish that refused this one.
  const publish = usePublishWithDialog(slug, () => window.open(liveUrl, '_blank', 'noopener'))
  return (
    <section aria-labelledby="versions-heading" className="space-y-2">
      <div className="flex items-center justify-between gap-2">
        {/* The heading is the disclosure: the title and its count, with a chevron that turns. The
            section is named by the title alone. */}
        <h2 className="min-w-0 text-label font-semibold">
          <button
            type="button"
            aria-expanded={open}
            aria-controls={`${id}-list`}
            aria-label={titleCountName('Versions', items.length)}
            onClick={() => onOpenChange(!open)}
            className="flex items-center gap-1 rounded-sm text-left focus-ring"
          >
            <ChevronRight aria-hidden="true" className={cn('size-4 text-muted-foreground transition-transform duration-[120ms] motion-reduce:transition-none', open && 'rotate-90')} />
            <TitleCount title={<span id="versions-heading">Versions</span>} count={items.length} />
          </button>
        </h2>
        {onNewVersion && (
          <Tooltip label="New version">
            <Button variant="outline" size="icon-sm" aria-label="New version" onClick={onNewVersion}>
              <Plus aria-hidden="true" />
            </Button>
          </Tooltip>
        )}
      </div>
      {outcome}
      {publish.error && <p role="alert" className="text-sm text-danger">{detailOf(publish.error)}</p>}
      {publish.dialog}
      <div id={`${id}-list`} hidden={!open} className="space-y-2 rounded-card bg-muted p-3.5">
      <p className="text-xs text-muted-foreground">
        {keptLine(keepHistory, keepDrafts)}
      </p>
      {versions.isPending && <p role="status" className="text-sm text-muted-foreground">Loading versions</p>}
      {versions.isError && <p role="alert" className="text-sm text-danger">The versions could not be loaded. {detailOf(versions.error)}</p>}
      {items.length > 0 && (
        <ul aria-label="Versions" className="-mx-3.5 -mb-3.5 divide-y border-t">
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
                    {[agoCompact(new Date(v.createdAt)), v.createdBy.name || v.createdBy.email, sourceWord[v.source] ?? v.source, `${formatCount(v.fileCount, 'file')}, ${formatBytes(v.totalBytes)}`].filter(Boolean).join(' · ')}
                  </p>
                  {v.note && <p className="mt-0.5 text-xs">{v.note}</p>}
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
                      className="inline-flex h-7 items-center rounded-md border border-input bg-card px-2.5 text-label font-medium hover:bg-subtle focus-ring"
                    >
                      Preview
                    </a>
                  )}
                  {/* A waiting draft gets the filled button; going back to a previous version is the outline one. */}
                  {canManage && !v.live && !v.purged && (v.status === 'ready' || v.status === 'superseded') && (
                    <Button variant={v.status === 'ready' ? 'primary' : 'outline'} size="sm" aria-label={`Publish version v${v.version}`} disabled={publish.isPending} onClick={() => publish.publish(v.id)}>
                      Publish
                    </Button>
                  )}
                </div>
              </li>
            )
          })}
        </ul>
      )}
      </div>
    </section>
  )
}
