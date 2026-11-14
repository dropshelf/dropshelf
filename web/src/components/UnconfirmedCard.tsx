import { Link } from 'react-router'
import type { DropLookup } from '../hooks/useDeployFlow'
import Button from './ui/Button'

/**
 * UnconfirmedCard is the upload whose answer this page never read. The server can take an archive
 * and start publishing before the 202 arrives, so neither "it failed" nor "it was cancelled" is
 * something this browser is in a position to say.
 *
 * What it is entitled to say is short, and this card is written from that list and nothing else:
 *
 * - What went out, and why the answer was lost. Both are this browser's own.
 * - That the server accepted it, when a 202 was actually read. The server writes that status only
 *   after the rows are committed, so with one in hand the deploy exists and is being published. It
 *   is the only claim about the server here that is not in doubt, and `accepted` carries it.
 * - What asking about the name answered, as an observation. DropLookup says why a drop of that name
 *   is not proof the upload landed and a 404 is not proof it did not, so the lookup is reported
 *   underneath as what was seen and the heading follows `accepted` alone, with one exception. An
 *   acceptance that was read and then no drop of that name is the combination where the lookup does
 *   settle something, because the 202 is written after the rows are committed: a drop of that name
 *   existed, and one that no longer answers has gone rather than being on its way.
 * - That nothing of the reader's is published under that name, when the drop of that name belongs to
 *   somebody else. That much a lookup does settle, because a drop this upload created would be
 *   theirs.
 * - Which drop is this upload's, but only with a 202 in hand: the server refuses an upload for a
 *   name that is anybody else's rather than accepting it, so the drop of the name it accepted this
 *   one for is this one.
 *
 * Everything else is unknown, and unknown is what it says. The reader is not left with only a
 * sentence, though: every door offered here is safe under all of the possibilities at once. Looking
 * again asks the same question and sends nothing. Try again puts the same files back in the form
 * under the same name, and sending them again then either publishes the one drop of that name or is
 * refused as a conflict, so it cannot leave two drops. The one shape where that does not hold is a
 * deploy that asked for no name, where a second attempt would ask for a second generated one, and
 * there is no Try again there at all. An upload the server has already accepted needs no second
 * attempt either.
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
  onLeave,
}: {
  reason: string
  accepted: boolean
  slug: string
  redeploy: boolean
  lookup: DropLookup
  onCheckAgain: () => void
  onRetry: () => void
  onStartOver: () => void
  /** onLeave closes the dialog the card sits in, when a link takes the reader elsewhere. */
  onLeave?: () => void
}) {
  // Three headings. Two of them follow the acceptance alone, because no lookup answer settles what
  // became of the upload.
  //
  // The third is the one combination where a lookup does settle something, and where saying "Still
  // publishing" was likelier false than true. A 202 is written only after the rows are committed and
  // it carries the drop, so with one in hand a drop of that name existed; a lookup that then finds
  // none is not an upload the server is still reading, because the row it would be reading towards is
  // already there. The drop has gone. It can only be an acceptance for a name that was asked for,
  // since a redeploy and a generated name are both skipped, so the drop that has gone is this
  // upload's by the same argument the present branch below uses to name it.
  const goneAfterAccepted = accepted && lookup.state === 'missing'
  const heading = goneAfterAccepted
    ? 'The drop this upload created is gone'
    : accepted
      ? 'Still publishing'
      : 'It is not known whether the upload arrived'

  // A name the server cannot replace is what makes a second attempt safe: for a new drop it
  // publishes one drop of that name or answers 409, and for an update it publishes a deploy of that
  // same drop or answers 409 while one is in progress. A deploy that asked for no name is the shape
  // that would become a second drop, and an acceptance that was read needs nothing sent again.
  const canRetry = !accepted && slug !== ''
  // Looking again is the first door wherever there is something to look at. It settles nothing for
  // the two skipped shapes, so it is not offered there.
  const canCheck = lookup.state !== 'skipped' && lookup.state !== 'looking'

  return (
    <div className="space-y-3 rounded-card border border-warning-line bg-warning-soft p-4">
      {/* One region over the heading, the reason and what the lookup found, so a screen reader is
          never told that something is unresolved without being told what is known about it. */}
      <div role="alert" className="space-y-1">
        <p className="font-medium text-warning">{heading}</p>
        <p className="text-sm">
          {accepted
            ? `The server accepted this upload and owns the deploy from here. Its answer could not be read, so this page has no deploy to follow: ${reason}`
            : `${reason} The server may have taken it and started publishing, or it may never have arrived.`}
        </p>

        {lookup.state === 'looking' && (
          <p className="text-sm text-muted-foreground" role="status">
            Looking for {slug}.
          </p>
        )}
        {/* Three things a drop of that name can be, and they are ordered rather than mixed. An owner
            who is not the reader rules this upload out, because a drop it created would be theirs.
            A 202 that was read rules it in, because the server refuses an upload for a name that is
            anybody else's rather than accepting it, so the drop it accepted this one for is this
            one. Those two cannot both be true, and if they ever look it, the third is what is said:
            one of the two answers is then not to be trusted, and the open question is the honest
            reading of a contradiction. */}
        {/* Why the tail says nothing about what the server did with the upload: it cannot. The
            refusal it used to name is one possibility and not an entailment, because a reader's own
            failed first deploy frees its slug at once (internal/deploy/service.go), so a third party
            can take the name in the interval before this lookup, and in that case the server accepted
            this upload rather than refusing it. What the answer does settle stands either way, and is
            all that is said. */}
        {lookup.state === 'present' &&
          (lookup.whose === 'theirs' && !accepted ? (
            <p className="text-sm text-muted-foreground">
              The drop called {slug} belongs to {lookup.drop.owner.name}, so this upload did not create it. Nothing of yours is
              published under that name.
            </p>
          ) : accepted && lookup.whose !== 'theirs' ? (
            <p className="text-sm text-muted-foreground">
              The drop it created for this upload is{' '}
              <a href={lookup.drop.url} target="_blank" rel="noopener noreferrer" className="break-all text-brand underline">
                {lookup.drop.url}
              </a>
              {lookup.drop.currentDeploy ? '. Something is serving there now.' : '. Nothing is serving there yet, so it answers with a holding page until this deploy is live.'}
            </p>
          ) : (
            <p className="text-sm text-muted-foreground">
              A drop called {slug} is there{lookup.whose === 'yours' ? ' and it is yours' : ''}:{' '}
              <a href={lookup.drop.url} target="_blank" rel="noopener noreferrer" className="break-all text-brand underline">
                {lookup.drop.url}
              </a>
              . Whether this upload is what created it cannot be told from here, and a name the server already has is one it
              refuses a new drop for. That drop's own page says what it is serving.
            </p>
          ))}
        {/* The same answer means two different things depending on whether a 202 was read, which is
            why it is two sentences and not one with a caveat. Without one, a 404 is genuinely
            uninformative. With one, the drop was committed before the answer was written, so a 404
            is the drop having gone rather than an upload still on its way, and the mechanism is
            worth naming because it is the reader's own failed deploy and not something they did. */}
        {lookup.state === 'missing' &&
          (accepted ? (
            <p className="text-sm text-muted-foreground">
              No drop called {slug} answered just now, and with the acceptance in hand that does settle something: the server
              commits the drop before it answers, so a drop of that name existed and none of that name answers any more. The
              likeliest way a drop this new goes is a first deploy that failed, which frees its name at once, and somebody
              deleting it is the other. Which of the two it was is not something this page can tell you.
            </p>
          ) : (
            <p className="text-sm text-muted-foreground">
              No drop called {slug} answered just now, which does not settle it either: the server takes the whole archive before
              it records the drop, so an upload it is still reading looks exactly like one that never arrived.
            </p>
          ))}
        {lookup.state === 'failed' && (
          <p className="text-sm text-muted-foreground">The drop could not be read either, so this is still open: {lookup.reason}</p>
        )}
        {lookup.state === 'skipped' &&
          (redeploy ? (
            <p className="text-sm text-muted-foreground">
              This was an update of {slug}, so nothing new can have been created: that address is either serving the version it
              served before or serving this upload. Its own page says which.
            </p>
          ) : (
            <p className="text-sm text-muted-foreground">
              This deploy asked for no name, so there is nothing to look up. Look in{' '}
              <Link to="/yours" onClick={onLeave} className="font-semibold text-brand underline underline-offset-[3px]">
                Your drops
              </Link>
              , newest first: if this one is there, the server has it. Deploying the same files again would ask for another name
              and could leave you with two drops.
            </p>
          ))}
        {/* What the second attempt actually does, next to the reason it is safe. The reader is being
            asked to consider sending an archive the server may already have, so the card owes them
            both. The name is named, because it is the whole of why this is safe. */}
        {canRetry && (
          <p className="text-sm text-muted-foreground">
            {lookup.state === 'present' && lookup.whose === 'theirs'
              ? `Try again puts these files back in the form with ${slug} in the name field, which is where to change it: that name is another drop's, so a second attempt under it is refused.`
              : `Try again puts these files back in the form with ${slug} as the name. Sending them again cannot leave you with two drops: the server either publishes the one drop of that name or refuses the second attempt with a conflict.`}
          </p>
        )}
      </div>

      {/* Never a card with one door: looking again is the first offer where there is anything to
          look at, and giving up on it is the last. */}
      <div className="flex flex-wrap gap-2">
        {canCheck && (
          <Button variant="outline" onClick={onCheckAgain}>
            Check again
          </Button>
        )}
        {canRetry && (
          <Button variant="outline" onClick={onRetry}>
            Try again
          </Button>
        )}
        <Button variant="outline" onClick={onStartOver}>
          Start over
        </Button>
      </div>
    </div>
  )
}
