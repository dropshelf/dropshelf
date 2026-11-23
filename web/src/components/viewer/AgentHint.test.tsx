import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'
import AgentHint from './AgentHint'
import { OpenConnect } from '../connect/openConnect'
import { renderApp } from '../../test/render'
import { drop as makeDrop, me } from '../../test/fixtures'
import type { Drop, Me } from '../../api/types'

beforeEach(() => localStorage.clear())
afterEach(() => vi.unstubAllGlobals())

const owned = (unresolved: number): Drop => ({ ...makeDrop('sales-dashboard', { role: 'owner' }), social: { likes: 0, comments: unresolved, likedByMe: false, bookmarkedByMe: false, openChangeRequests: unresolved } })

// expectNoHint waits for me's answer to be rendered before looking, so an absent hint is not just
// one that has not arrived yet.
async function expectNoHint() {
  await vi.waitFor(() => expect(fetch).toHaveBeenCalled())
  await new Promise((r) => setTimeout(r, 30))
  expect(screen.queryByText(/can read (this|these)/)).not.toBeInTheDocument()
  expect(screen.queryByRole('button', { name: 'Dismiss' })).not.toBeInTheDocument()
}

function asMe(agent: Me['agent']) {
  vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ...me, agent }))))
}

test('with no agent connected it offers to connect one', async () => {
  asMe({ connected: false, clientName: null, hasReadComments: false })
  renderApp(<AgentHint drop={owned(2)} me={me} />)
  expect(await screen.findByText('Your agent can read these 2 change requests and fix them.')).toBeInTheDocument()
  expect(screen.getByRole('link', { name: 'Connect an agent' })).toHaveAttribute('href', '/connect')
})

test('inside the app it opens Connect your agent over the drop, without leaving it', async () => {
  asMe({ connected: false, clientName: null, hasReadComments: false })
  const open = vi.fn()
  renderApp(
    <OpenConnect.Provider value={open}>
      <AgentHint drop={owned(2)} me={me} />
    </OpenConnect.Provider>,
  )
  const connect = await screen.findByRole('button', { name: 'Connect an agent' })
  expect(screen.queryByRole('link', { name: 'Connect an agent' })).toBeNull()
  await userEvent.click(connect)
  expect(open).toHaveBeenCalledOnce()
})

test('one change request reads as one', async () => {
  asMe({ connected: false, clientName: null, hasReadComments: false })
  renderApp(<AgentHint drop={owned(1)} me={me} />)
  expect(await screen.findByText('Your agent can read this change request and fix it.')).toBeInTheDocument()
})

test('with an agent connected that has not read comments it says what to ask', async () => {
  asMe({ connected: true, clientName: 'Claude Code', hasReadComments: false })
  renderApp(<AgentHint drop={owned(2)} me={me} />)
  expect(await screen.findByText('Claude Code can read these 2 change requests and fix them. Ask it:')).toBeInTheDocument()
  expect(screen.getByText('Fix the comments on sales-dashboard')).toBeInTheDocument()
})

test('once the agent has read comments it says nothing', async () => {
  asMe({ connected: true, clientName: 'Claude Code', hasReadComments: true })
  renderApp(<AgentHint drop={owned(2)} me={me} />)
  await expectNoHint()
})

test('a reader who cannot edit the drop sees nothing', async () => {
  asMe({ connected: false, clientName: null, hasReadComments: false })
  renderApp(<AgentHint drop={{ ...owned(2), role: null }} me={me} />)
  await expectNoHint()
})

test('nothing unresolved, nothing shown', async () => {
  asMe({ connected: false, clientName: null, hasReadComments: false })
  renderApp(<AgentHint drop={owned(0)} me={me} />)
  await expectNoHint()
})

test('dismissed stays dismissed for the same state, and comes back when the state changes', async () => {
  asMe({ connected: false, clientName: null, hasReadComments: false })
  const first = renderApp(<AgentHint drop={owned(2)} me={me} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Dismiss' }))
  expect(screen.queryByText('Your agent can read these 2 change requests and fix them.')).not.toBeInTheDocument()
  first.unmount()

  renderApp(<AgentHint drop={owned(2)} me={me} />).unmount()
  expect(screen.queryByText('Your agent can read these 2 change requests and fix them.')).not.toBeInTheDocument()

  asMe({ connected: true, clientName: 'Claude Code', hasReadComments: false })
  renderApp(<AgentHint drop={owned(2)} me={me} />)
  expect(await screen.findByText(/^Claude Code can read these/)).toBeInTheDocument()
})

test('a dismissal is the person\'s own, not everyone\'s on this browser', async () => {
  asMe({ connected: false, clientName: null, hasReadComments: false })
  const first = renderApp(<AgentHint drop={owned(2)} me={me} />)
  await userEvent.click(await screen.findByRole('button', { name: 'Dismiss' }))
  first.unmount()
  renderApp(<AgentHint drop={owned(2)} me={{ ...me, id: 'SOMEONE-ELSE' }} />)
  expect(await screen.findByText('Your agent can read these 2 change requests and fix them.')).toBeInTheDocument()
})

test('a client with no name reads as your agent', async () => {
  asMe({ connected: true, clientName: '', hasReadComments: false })
  renderApp(<AgentHint drop={owned(2)} me={me} />)
  expect(await screen.findByText(/^Your agent can read these 2 change requests and fix them\. Ask it:/)).toBeInTheDocument()
})

test("an admin sees no hint on a colleague's drop", async () => {
  asMe({ connected: false, clientName: null, hasReadComments: false })
  renderApp(<AgentHint drop={{ ...owned(2), role: null }} me={{ ...me, admin: true }} />)
  await expectNoHint()
})
