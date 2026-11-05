import { screen } from '@testing-library/react'
import { renderApp } from '../test/render'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import type { DropLookup } from '../hooks/useDeployFlow'
import type { Drop } from '../api/types'
import UnconfirmedCard from './UnconfirmedCard'

// This card is what a reader is left with when the answer to their upload was never read, so what it
// is allowed to say is the whole subject: two reviews found it stating conclusions a drop lookup
// cannot support, in both directions. Each test here is one state and the sentence it is entitled
// to, and the doors it offers.

const drop: Drop = { name: null, description: null, slug: 'lunch', type: 'site', url: 'http://lunch.drop.localhost:8080', owner: { id: 'A', email: 'a@example.com', name: 'Ada' }, visibility: 'public', role: 'owner' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false, openChangeRequests: 0 }, retention: '7d', expiresAt: null, currentDeploy: null, waitingVersion: null, createdAt: '', updatedAt: '' }

const lost = 'The connection to the server was lost before its answer arrived.'

function card(props: { accepted?: boolean; slug?: string; redeploy?: boolean; lookup: DropLookup }) {
  const onRetry = vi.fn()
  const onCheckAgain = vi.fn()
  const onStartOver = vi.fn()
  renderApp(
    <UnconfirmedCard
      reason={lost}
      accepted={props.accepted ?? false}
      slug={props.slug ?? 'lunch'}
      redeploy={props.redeploy ?? false}
      lookup={props.lookup}
      onCheckAgain={onCheckAgain}
      onRetry={onRetry}
      onStartOver={onStartOver}
    />,
  )
  return { said: screen.getByRole('alert'), onRetry, onCheckAgain, onStartOver }
}

const doors = () => screen.getAllByRole('button').map((b) => b.textContent)

// A drop of that name being there is not proof the upload was received: any member may read any
// drop, and a lost 409 for a name that was already taken is followed by a lookup that finds exactly
// this. So the heading stays on the open question and the paragraph reports what was seen.
test('a drop of that name is reported as seen, not as proof the upload landed', () => {
  const { said } = card({ lookup: { state: 'present', drop, whose: 'yours' } })
  expect(said).toHaveTextContent('It is not known whether the upload arrived')
  expect(said).toHaveTextContent('A drop called lunch is there and it is yours')
  expect(said).toHaveTextContent('Whether this upload is what created it cannot be told from here')
  expect(said).not.toHaveTextContent(/so the server has this upload/i)
  expect(screen.getByRole('link', { name: drop.url })).toBeInTheDocument()
})

// Without a signed-in reader to compare against, even that much is not said.
test('a drop of that name with nobody to compare against is not called yours', () => {
  const { said } = card({ lookup: { state: 'present', drop, whose: 'unknown' } })
  expect(said).toHaveTextContent('A drop called lunch is there:')
  expect(said).not.toHaveTextContent(/is yours/i)
})

// The one direction a lookup does settle. A drop this upload created would belong to the reader, so
// one that belongs to somebody else was not created by it, and that is worth saying plainly: it is
// also the case the old card told the reader their upload had landed.
test('a drop of that name owned by somebody else settles that this upload did not create it', () => {
  const { said } = card({ lookup: { state: 'present', drop: { ...drop, owner: { id: 'B', email: 'b@example.com', name: 'Bo' } }, whose: 'theirs' } })
  expect(said).toHaveTextContent('The drop called lunch belongs to Bo, so this upload did not create it')
  expect(said).toHaveTextContent('Nothing of yours is published under that name')
  // And it settles nothing about what the server did with the upload. A failed first deploy frees
  // its slug at once, so a third party can take the name in the interval before the lookup, and the
  // server accepted this upload rather than refusing it for the name.
  expect(said).not.toHaveTextContent(/refused it for the name/i)
  // The name is where the retry has to change, so the card says so rather than promising a publish.
  expect(said).toHaveTextContent(/which is where to change it/)
  expect(doors()).toEqual(['Check again', 'Try again', 'Start over'])
})

// The other direction, and the one that did the damage: a 404 was read as an archive that never
// arrived, which offered a retry under a form with an empty name.
test('no drop of that name is not proof the upload never arrived', () => {
  const { said } = card({ lookup: { state: 'missing' } })
  expect(said).toHaveTextContent('It is not known whether the upload arrived')
  expect(said).toHaveTextContent('No drop called lunch answered just now, which does not settle it either')
  expect(said).toHaveTextContent('the server takes the whole archive before it records the drop')
  expect(said).not.toHaveTextContent(/did not arrive|never reached the server/i)
})

// A 202 is the one claim about the server that is not in doubt, because the server writes it only
// after the rows are committed. It is also the one place a drop of that name can be attributed to
// this upload: the server would have refused the upload rather than accepting it if the name had
// been anybody else's.
test('an acceptance that was read is still publishing, and names the drop it created', () => {
  const { said } = card({ accepted: true, lookup: { state: 'present', drop, whose: 'yours' } })
  expect(said).toHaveTextContent('Still publishing')
  expect(said).toHaveTextContent('The server accepted this upload and owns the deploy from here')
  expect(said).toHaveTextContent('The drop it created for this upload is')
  expect(said).toHaveTextContent('Nothing is serving there yet')
  // Nothing needs sending again, so nothing offers to.
  expect(doors()).toEqual(['Check again', 'Start over'])
})

// The two answers that attribute a drop cannot both be trusted at once: the server refuses an upload
// for a name that is somebody else's rather than accepting it, so a read 202 and an owner who is not
// the reader contradict each other. A contradiction is not a licence to pick one, so the card says
// the open question instead.
test('an acceptance contradicted by the owner of that name falls back to the open question', () => {
  const { said } = card({ accepted: true, lookup: { state: 'present', drop: { ...drop, owner: { id: 'B', email: 'b@example.com', name: 'Bo' } }, whose: 'theirs' } })
  expect(said).toHaveTextContent('Still publishing')
  expect(said).toHaveTextContent('Whether this upload is what created it cannot be told from here')
  expect(said).not.toHaveTextContent(/created for this upload/)
  expect(said).not.toHaveTextContent(/belongs to Bo/)
  // Still no second attempt: the acceptance is the half of the contradiction that is about the
  // upload, and nothing is sent again while it stands.
  expect(doors()).toEqual(['Check again', 'Start over'])
})

// The one combination where the lookup does settle something, and the third place in this card where
// the reading was stronger than the answer, in the other direction. A 202 is written after the rows
// are committed and carries the drop, so a drop of that name existed; nothing of that name answering
// now cannot be an upload the server is still reading, because the row it would be reading towards is
// already there. So neither "Still publishing" nor the sentence about an archive still being read
// belongs here.
test('an acceptance followed by no drop of that name says the drop has gone, not that it is publishing', () => {
  const { said } = card({ accepted: true, lookup: { state: 'missing' } })
  expect(said).toHaveTextContent('The drop this upload created is gone')
  expect(said).not.toHaveTextContent('Still publishing')
  expect(said).toHaveTextContent('a drop of that name existed and none of that name answers any more')
  expect(said).toHaveTextContent('a first deploy that failed, which frees its name at once')
  expect(said).not.toHaveTextContent(/still reading|takes the whole archive before/i)
  // Which of the two it was is the server's record and not this page's, and it is not claimed.
  expect(said).toHaveTextContent('not something this page can tell you')
  // The doors are unchanged: nothing is sent again while an acceptance stands, and looking again is
  // safe under every reading of this.
  expect(doors()).toEqual(['Check again', 'Start over'])
})

test('a lookup that could not be made leaves the question open and offers to ask again', () => {
  const { said, onCheckAgain } = card({ lookup: { state: 'failed', reason: 'Failed to fetch' } })
  expect(said).toHaveTextContent('It is not known whether the upload arrived')
  expect(said).toHaveTextContent('The drop could not be read either, so this is still open: Failed to fetch')
  expect(doors()).toEqual(['Check again', 'Try again', 'Start over'])
  expect(onCheckAgain).not.toHaveBeenCalled()
})

// The shape that could become a second drop, and the only one with no second attempt on offer.
test('a deploy that asked for no name offers no retry at all', () => {
  const { said } = card({ slug: '', lookup: { state: 'skipped' } })
  expect(said).toHaveTextContent('This deploy asked for no name, so there is nothing to look up')
  // The card shows in a dialog and over any page, so it points at the list rather than "below".
  expect(said).not.toHaveTextContent('listed below')
  expect(screen.getByRole('link', { name: 'Your drops' })).toHaveAttribute('href', '/yours')
  expect(said).toHaveTextContent('could leave you with two drops')
  expect(doors()).toEqual(['Start over'])
})

// The card shows in the outcome dialog, so following its link closes the dialog it sits in.
test('following the Your drops link leaves the card', async () => {
  const onLeave = vi.fn()
  renderApp(<UnconfirmedCard reason={lost} accepted={false} slug="" redeploy={false} lookup={{ state: 'skipped' }} onCheckAgain={() => {}} onRetry={() => {}} onStartOver={() => {}} onLeave={onLeave} />)
  await userEvent.click(screen.getByRole('link', { name: 'Your drops' }))
  expect(onLeave).toHaveBeenCalled()
})

// An update names a drop that is there either way, so it is not looked up, and its retry is safe for
// the same reason every offered retry is: the name is fixed.
test('an update says nothing new can have been created and what a second attempt does', async () => {
  const { said, onRetry } = card({ slug: 'lunch', redeploy: true, lookup: { state: 'skipped' } })
  expect(said).toHaveTextContent('This was an update of lunch, so nothing new can have been created')
  expect(said).toHaveTextContent('Sending them again cannot leave you with two drops')
  expect(said).toHaveTextContent('refuses the second attempt with a conflict')
  expect(doors()).toEqual(['Try again', 'Start over'])
  await userEvent.click(screen.getByRole('button', { name: /try again/i }))
  expect(onRetry).toHaveBeenCalledOnce()
})

// While the question is out there is nothing to look at yet, so the only doors are the ones that
// cannot make it worse.
test('a lookup in flight says what it is looking for and offers no second look', () => {
  const { said } = card({ lookup: { state: 'looking' } })
  expect(said).toHaveTextContent('Looking for lunch')
  expect(doors()).toEqual(['Try again', 'Start over'])
})
