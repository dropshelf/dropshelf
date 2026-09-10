import type { SiteLookup } from '../hooks/useDeployFlow'
import Button from './ui/Button'

/**
 * UnconfirmedCard is the upload whose answer this page never read. The server can take an archive
 * and start publishing before the 202 arrives, so neither "it failed" nor "it was cancelled" is
 * something this browser is in a position to say, and the card says only what it can establish: what
 * went out, why the answer was lost, and what asking the server about the site answered.
 *
 * What it must never do is invite a retry that could publish the same archive twice. A deploy that
 * asked for no name would get a second generated one, so Try again is offered only where a second
 * attempt cannot become a second site: after the server has said there is no such site, and for a
 * redeploy, whose name is fixed and which the server refuses outright while a deploy of it is in
 * progress.
 */
export default function UnconfirmedCard({
  reason,
  accepted,
  slug,
  redeploy,
  lookup,
  onCheckAgain,
  onRetry,
  onStartOver,
}: {
  reason: string
  accepted: boolean
  slug: string
  redeploy: boolean
  lookup: SiteLookup
  onCheckAgain: () => void
  onRetry: () => void
  onStartOver: () => void
}) {
  // The heading follows what is settled and nothing else: an acknowledged 202 and a site that is
  // there under the name this deploy asked for are both a deploy in progress, a 404 for that name is
  // an archive that never landed, and everything else is the open question. A redeploy never reaches
  // either of the settled answers, which is why its lookup is skipped rather than reported.
  const publishing = accepted || lookup.state === 'found'
  const nothingLanded = !publishing && lookup.state === 'absent'
  const heading = publishing
    ? 'Still publishing'
    : nothingLanded
      ? 'The upload did not arrive'
      : 'It is not known whether the upload arrived'

  const canRetry = !accepted && (redeploy || lookup.state === 'absent')
  // Looking again is the first door wherever there is something to look at. It settles nothing for
  // the two skipped shapes, so it is not offered there.
  const canCheck = lookup.state !== 'skipped' && lookup.state !== 'looking'

  return (
    <div className={`space-y-3 rounded-xl border p-6 ${nothingLanded ? 'border-red-200 bg-red-50' : 'border-amber-200 bg-amber-50'}`}>
      {/* One region over the heading, the reason and what the lookup found, so a screen reader is
          never told that something is unresolved without being told what is known about it. */}
      <div role="alert" className="space-y-1">
        <p className={`font-medium ${nothingLanded ? 'text-red' : 'text-amber'}`}>{heading}</p>
        <p className="text-sm">
          {accepted
            ? `The server accepted this upload and owns the deploy from here. Its answer could not be read, so this page has no deploy to follow: ${reason}`
            : `${reason} The server may have taken it and started publishing, or it may never have arrived.`}
        </p>

        {lookup.state === 'looking' && (
          <p className="text-sm text-muted" role="status">
            Looking for {slug}.
          </p>
        )}
        {lookup.state === 'found' && (
          <p className="text-sm text-muted">
            The site {slug} is there, so the server has this upload:{' '}
            <a href={lookup.site.url} target="_blank" rel="noopener noreferrer" className="break-all text-brand underline">
              {lookup.site.url}
            </a>
            {lookup.site.currentDeploy ? '. It is live.' : '. It shows a holding page until the deploy is live.'}
          </p>
        )}
        {lookup.state === 'absent' && (
          <p className="text-sm text-muted">
            There is no site called {slug}, so the archive never reached the server. Sending it again publishes it once.
          </p>
        )}
        {lookup.state === 'failed' && (
          <p className="text-sm text-muted">The site could not be read either, so this is still open: {lookup.reason}</p>
        )}
        {lookup.state === 'skipped' &&
          (redeploy ? (
            <p className="text-sm text-muted">
              This was an update of {slug}, so nothing new can have been created: that address is either serving the version it
              served before or serving this upload. Its own page says which. Sending the same files again publishes them once,
              and is refused while a deploy of {slug} is still running.
            </p>
          ) : (
            <p className="text-sm text-muted">
              This deploy asked for no name, so there is nothing to look up. Your sites are listed below, newest first: if this
              one is there, the server has it. Deploying the same files again would ask for another name and could leave you
              with two sites.
            </p>
          ))}
      </div>

      {/* Never a card with one door: looking again is the first offer where there is anything to
          look at, and giving up on it is the last. */}
      <div className="flex flex-wrap gap-2">
        {canCheck && (
          <Button variant="secondary" onClick={onCheckAgain}>
            Check again
          </Button>
        )}
        {canRetry && (
          <Button variant="secondary" onClick={onRetry}>
            Try again
          </Button>
        )}
        <Button variant="secondary" onClick={onStartOver}>
          Start over
        </Button>
      </div>
    </div>
  )
}
