import { Copy, ExternalLink, RotateCw } from 'lucide-react'
import { useState, type RefObject } from 'react'
import type { Drop, Version } from '../../api/types'
import { cn } from '../ui/cn'
import Button from '../ui/Button'
import DropPicture from '../ui/DropPicture'
import Tooltip from '../ui/Tooltip'

export type Width = 'desktop' | 'tablet' | 'phone'

const widths: Record<Width, string> = { desktop: 'w-full', tablet: 'w-[768px] max-w-full', phone: 'w-[390px] max-w-full' }

/**
 * Stage is the website itself under an address bar with Reload, at desktop, tablet (768px) or phone
 * (390px) width. Every published drop is framed, restricted and private ones too: the dashboard sits
 * on the drop domain itself (publicBaseURL's host is baseDomain), so the drop's host is same-site and
 * the visitor cookie set at sign-in reaches the frame, and the host lets the dashboard frame it
 * (frame-ancestors). A drop with nothing published has no website, so its picture and Open website stand
 * in. Previewing a version loads its own address, with a banner under the address bar and "Back to
 * published".
 *
 * frameRef and onFrameLoad hand the frame to the pin bridge (usePinBridge), which talks to the pin
 * script inside it and starts its handshake on every load. While a spot is being picked, a hint over
 * the frame says how to pick and how to stop (design 2026-10-24 section 16).
 */
export default function Stage({ drop, width, preview, onBackToLive, onCopy, frameRef, onFrameLoad, commenting = false, at }: {
  drop: Drop
  /** onCopy copies the address the bar shows: the drop's, a page of it, or a version's preview. */
  onCopy: (url: string) => void
  width: Width
  preview: Version | null
  onBackToLive: () => void
  frameRef?: RefObject<HTMLIFrameElement | null>
  onFrameLoad?: () => void
  commenting?: boolean
  /** at is a page of the live drop to show instead of its front page, and a count that reloads it when asked again. */
  at?: { path: string; n: number }
}) {
  const [nonce, setNonce] = useState(0)
  const [loaded, setLoaded] = useState(false)
  const url = preview?.previewUrl ?? (at ? new URL(at.path, drop.url).href : drop.url)
  const framable = drop.currentDeploy !== null && (!preview || !!preview.previewUrl)
  return (
    <div className="flex min-h-0 min-w-0 flex-1 flex-col bg-muted dark:bg-background">
      {/* The address bar: Reload outside on the left, as a browser's is; Copy address inside the box,
          on its right, so it copies what the box shows. 52px with its rule, the height of the panel's
          tab row beside it, so the two rules line up across the viewer. */}
      <div className="flex h-13 shrink-0 items-center gap-2 border-b bg-card px-3">
        <Tooltip label="Reload">
          <Button variant="ghost" size="icon" aria-label="Reload" onClick={() => setNonce((n) => n + 1)} disabled={!framable}>
            <RotateCw aria-hidden="true" />
          </Button>
        </Tooltip>
        <div className="flex min-w-0 flex-1 items-center rounded-md border bg-subtle py-0.5 pr-0.5 pl-2.5">
          <span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">{url}</span>
          <Tooltip label="Copy address">
            <button type="button" aria-label="Copy address" onClick={() => onCopy(url)} className="grid size-6 shrink-0 place-items-center rounded-inner text-muted-foreground hover:bg-muted hover:text-foreground focus-ring [&_svg]:size-3.5">
              <Copy aria-hidden="true" />
            </button>
          </Tooltip>
        </div>
      </div>
      {/* A version being previewed says so under the address bar, over the page it is about. */}
      {preview && (
        <div className="flex items-center gap-3 border-b border-warning-line bg-warning-soft px-4 py-2 text-sm text-warning">
          {/* A version is files; the drop's data and uploaded assets are the live ones (design 2026-11-11 section 6.12). */}
          <span className="font-semibold">Previewing v{preview.version}, which is not published. It uses this drop's live data and assets.</span>
          <Button variant="outline" size="sm" onClick={onBackToLive} className="ml-auto">
            Back to published
          </Button>
        </div>
      )}
      <div className="flex min-h-0 flex-1 justify-center overflow-auto p-4">
        <div className={cn('relative min-h-[320px] overflow-hidden rounded-card border bg-card shadow-sm', widths[width])}>
          {framable ? (
            <>
              {!loaded && <DropPicture slug={drop.slug} className="absolute inset-0 h-full bg-card" />}
              <iframe
                key={`${url}#${nonce}#${at?.n ?? 0}`}
                ref={frameRef}
                title={`${drop.slug} website`}
                src={url}
                sandbox="allow-scripts allow-same-origin allow-forms allow-popups"
                onLoad={() => {
                  setLoaded(true)
                  onFrameLoad?.()
                }}
                className={cn('h-full w-full border-0 transition-opacity duration-300', loaded ? 'opacity-100' : 'opacity-0')}
              />
              {commenting && (
                <div className="pointer-events-none absolute inset-x-0 bottom-3 flex justify-center px-3">
                  <p role="status" className="rounded-full bg-inverse px-3 py-1.5 text-xs font-medium text-inverse-foreground shadow-md">
                    Click the part you mean · Esc to stop
                  </p>
                </div>
              )}
            </>
          ) : (
            <div className="flex h-full flex-col">
              <DropPicture slug={drop.slug} />
              <div className="flex flex-1 flex-col items-center justify-center gap-3 p-6 text-center text-sm text-muted-foreground">
                <p>{drop.currentDeploy === null ? 'Nothing is published yet.' : 'This version has no address of its own to show here.'}</p>
                <a href={url} target="_blank" rel="noopener noreferrer" className="inline-flex h-9 items-center gap-2 rounded-md border border-input bg-card px-3 text-sm font-medium text-foreground hover:bg-subtle focus-ring [&_svg]:size-4">
                  <ExternalLink aria-hidden="true" />
                  Open website
                </a>
              </div>
            </div>
          )}
        </div>
      </div>
    </div>
  )
}
