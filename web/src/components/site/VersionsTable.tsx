import { detailOf } from '../../api/client'
import { usePublishVersion, useSiteVersions } from '../../api/queries'
import type { Version } from '../../api/types'
import { formatBytes, formatCount } from '../../lib/format'
import { relative } from '../../lib/expiry'
import Button from '../ui/Button'

const cell = 'whitespace-nowrap py-2 pr-3 text-sm'

// Where the upload came from, in the words the reader knows the two doors by: a browser session is
// the dashboard, and a token is the API, which is what the CLI uses. internal/api/sites.go picks
// between them on the principal's kind and nothing else.
const sourceWord: Record<Version['source'], string> = { web: 'Dashboard', api: 'API' }

function statusWord(v: Version): string {
  if (v.live) return 'Live'
  if (v.purged) return 'No longer available'
  switch (v.status) {
    case 'ready': return 'Draft'
    case 'superseded': return 'Previous'
    case 'pending': return 'Uploading'
    case 'failed': return 'Failed'
    default: return v.status
  }
}

/**
 * VersionsTable is every deploy of one site, newest first. A manager can preview any version that
 * still has its files, stop previewing, and make one live; everyone else reads. Preview opens the
 * site host's reserved path in a new tab, where the cookie takes effect.
 *
 * The preview address is the server's own, printed as it arrived. It is never assembled here from
 * the site address and a deploy id: the server is the only side that knows which versions still have
 * objects behind them, and it says so by leaving previewUrl off the ones that do not, which is also
 * why a version without one is offered no preview control at all.
 *
 * Both preview paths are gated on canManage because internal/serve gates them the same way: it
 * answers a non-manager with its unknown-address page, so a link offered to anyone else would lead
 * to a 404 that looks like the site has gone.
 */
export default function VersionsTable({ slug, siteUrl, canManage, keepHistory }: { slug: string; siteUrl: string; canManage: boolean; keepHistory: number }) {
  const versions = useSiteVersions(slug)
  const publish = usePublishVersion(slug)
  const items = versions.data?.items ?? []
  return (
    <section aria-labelledby="versions-heading" className="space-y-2">
      <h2 id="versions-heading" className="text-lg font-semibold">Versions</h2>
      <p className="text-sm text-muted">
        {keepHistory === 0
          ? 'Only the live version is kept on this instance, so there is no older one to go back to.'
          : `Besides the live one, the newest ${keepHistory} ${keepHistory === 1 ? 'version is' : 'versions are'} kept.`}{' '}
        Preview shows a version to you alone at the site's address.
      </p>
      {versions.isPending && <p role="status" className="text-sm text-muted">Loading versions</p>}
      {versions.isError && <p role="alert" className="text-sm text-red">The versions could not be loaded. {detailOf(versions.error)}</p>}
      {publish.isError && <p role="alert" className="text-sm text-red">{detailOf(publish.error)}</p>}
      {items.length > 0 && (
        <div className="overflow-x-auto rounded-xl border border-gray-200 bg-white">
          <table aria-label="Versions" className="w-full text-left">
            <thead className="text-xs uppercase text-muted">
              <tr>
                <th scope="col" className={cell}>Uploaded</th>
                <th scope="col" className={cell}>By</th>
                <th scope="col" className={cell}>Source</th>
                <th scope="col" className={cell}>Size</th>
                <th scope="col" className={cell}>State</th>
                <th scope="col" className={cell}><span className="sr-only">Actions</span></th>
              </tr>
            </thead>
            <tbody>
              {items.map((v) => (
                <tr key={v.id} className="border-t border-gray-100">
                  <td className={cell}>{relative(new Date(), new Date(v.createdAt))}</td>
                  <td className={cell}>{v.createdBy.email}</td>
                  <td className={`${cell} text-muted`}>{sourceWord[v.source]}</td>
                  <td className={`${cell} text-muted`}>{formatCount(v.fileCount, 'file')}, {formatBytes(v.totalBytes)}</td>
                  <td className={cell}>{statusWord(v)}{v.status === 'failed' && v.error ? `: ${v.error}` : ''}</td>
                  <td className={`${cell} text-right`}>
                    {/* Every action names its version: a history of ten rows otherwise announces ten
                        buttons called Make live with nothing to tell them apart. */}
                    {canManage && v.previewUrl && (
                      <a href={v.previewUrl} target="_blank" rel="noopener noreferrer" aria-label={`Preview version ${v.id}`} className="mr-2 text-brand underline">Preview</a>
                    )}
                    {canManage && !v.live && !v.purged && (v.status === 'ready' || v.status === 'superseded') && (
                      <Button variant="secondary" aria-label={`Make live version ${v.id}`} disabled={publish.isPending} onClick={() => publish.mutate(v.id)}>Make live</Button>
                    )}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {/* The cookie belongs to the site host and lasts an hour, so the dashboard cannot clear it and
          a manager who previewed once would go on being shown that version everywhere on the site.
          The reserved path that clears it is the only way back, so the page offers it. */}
      {canManage && (
        <p className="text-sm text-muted">
          A preview lasts an hour or until you{' '}
          <a href={`${siteUrl}/_dropshelf/preview/off`} target="_blank" rel="noopener noreferrer" className="text-brand underline">stop previewing</a>.
        </p>
      )}
    </section>
  )
}
