import { act, fireEvent, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import type { Deploy, Site } from '../api/types'
import ResultCard from './ResultCard'
import { renderApp } from '../test/render'

const site: Site = { slug: 'lunch', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public', social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: '2026-09-14T12:00:00Z', currentDeploy: null, createdAt: '', updatedAt: '' }
const deploy: Deploy = { id: 'D', version: 1, status: 'live', fileCount: 12, totalBytes: 183422, source: 'web', createdAt: '' }

afterEach(() => vi.unstubAllGlobals())

test('shows the URL, opens in a new tab, copies, lists warnings', async () => {
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
  const onAgain = vi.fn()
  renderApp(<ResultCard site={site} deploy={deploy} warnings={['No index.html at the top level.']} onAgain={onAgain} />)
  const open = screen.getByRole('link', { name: /open/i })
  expect(open).toHaveAttribute('href', 'https://lunch.drop.example.com')
  expect(open).toHaveAttribute('target', '_blank')
  expect(open).toHaveAttribute('rel', expect.stringContaining('noopener'))
  await userEvent.click(screen.getByRole('button', { name: /copy/i }))
  expect(writeText).toHaveBeenCalledWith('https://lunch.drop.example.com')
  expect(await screen.findByText('Copied')).toBeInTheDocument()
  expect(screen.getByText('No index.html at the top level.')).toBeInTheDocument()
  expect(screen.getByText(/12 files/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: /deploy another/i }))
  expect(onAgain).toHaveBeenCalled()
})

// The URL is the whole point of the card, so it is on screen as text as well as inside the link: a
// clipboard the browser refuses still leaves the reader something to select.
test('a clipboard that refuses says so rather than doing nothing', async () => {
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn(async () => Promise.reject(new Error('denied'))) } })
  renderApp(<ResultCard site={site} deploy={deploy} warnings={[]} onAgain={vi.fn()} />)
  await userEvent.click(screen.getByRole('button', { name: /copy/i }))
  expect(await screen.findByRole('button', { name: /copy did not work/i })).toBeInTheDocument()
  expect(screen.getByText(site.url)).toBeInTheDocument()
})

// Not every context has a clipboard at all: the API is missing outside a secure context.
test('a browser with no clipboard API does not throw', async () => {
  vi.stubGlobal('navigator', { ...navigator, clipboard: undefined })
  renderApp(<ResultCard site={site} deploy={deploy} warnings={[]} onAgain={vi.fn()} />)
  await userEvent.click(screen.getByRole('button', { name: /copy/i }))
  expect(await screen.findByRole('button', { name: /copy did not work/i })).toBeInTheDocument()
})

// Each copy is its own piece of feedback, so the two seconds start again from the click that earned
// them rather than running out on a clock the first copy started.
test('a second copy restarts the two-second label', async () => {
  vi.useFakeTimers()
  try {
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn(async () => {}) } })
    renderApp(<ResultCard site={site} deploy={deploy} warnings={[]} onAgain={vi.fn()} />)
    const button = screen.getByRole('button', { name: 'Copy URL' })
    // fireEvent rather than userEvent, which drives timers of its own; the clipboard write resolves
    // in a microtask, which the empty act flushes.
    fireEvent.click(button)
    await act(async () => {})
    expect(button).toHaveTextContent('Copied')

    act(() => {
      vi.advanceTimersByTime(1500)
    })
    expect(button).toHaveTextContent('Copied')
    fireEvent.click(button)
    await act(async () => {})

    // 3s after the first copy and 1.5s after the second: a timer that was never restarted has fired
    // by now and put the label back.
    act(() => {
      vi.advanceTimersByTime(1500)
    })
    expect(button).toHaveTextContent('Copied')
    act(() => {
      vi.advanceTimersByTime(600)
    })
    expect(button).toHaveTextContent('Copy URL')
  } finally {
    vi.useRealTimers()
  }
})

test('a deploy with one file and no warnings still reads correctly', () => {
  renderApp(<ResultCard site={site} deploy={{ ...deploy, fileCount: 1, totalBytes: 4 }} warnings={[]} onAgain={vi.fn()} />)
  expect(screen.getByText('1 file, 4 B')).toBeInTheDocument()
  expect(screen.queryByRole('status')).not.toBeInTheDocument()
})

// A draft is a deploy the server finished and did not publish, which is what the form's unticked
// Publish now asks for. Nothing about the address changed, so offering Open and Copy would send the
// reader to the version that was already there and tell them nothing about the one they just made.
test('a draft says it is not live and points at the site page', () => {
  const site = { slug: 'lunch', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
  const deploy = { id: 'D', version: 1, status: 'ready' as const, fileCount: 2, totalBytes: 10, source: 'web' as const, createdAt: '' }
  renderApp(<ResultCard site={site} deploy={deploy} warnings={[]} onAgain={() => {}} />)
  expect(screen.getByText(/uploaded as a draft/i)).toBeInTheDocument()
  expect(screen.getByRole('link', { name: /publish it from the site page/i })).toHaveAttribute('href', '/sites/lunch')
  expect(screen.queryByRole('link', { name: /open in a new tab/i })).not.toBeInTheDocument()
})

// The name goes into a path, and a slug is a subdomain label rather than a path segment, so the one
// thing that could ever need escaping is escaped rather than trusted to be absent.
test('a draft of a site whose name would need escaping still links to it', () => {
  const site = { slug: 'a b', url: 'https://x.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
  const deploy = { id: 'D', version: 1, status: 'ready' as const, fileCount: 2, totalBytes: 10, source: 'web' as const, createdAt: '' }
  renderApp(<ResultCard site={site} deploy={deploy} warnings={[]} onAgain={() => {}} />)
  expect(screen.getByRole('link', { name: /publish it from the site page/i })).toHaveAttribute('href', '/sites/a%20b')
})

// A draft collects the same warnings a published deploy does, and Deploy another is the same way on.
test('a draft still shows its warnings and offers Deploy another', async () => {
  const site = { slug: 'lunch', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, visibility: 'public' as const, social: { likes: 0, comments: 0, likedByMe: false, bookmarkedByMe: false }, retention: '7d', expiresAt: null, currentDeploy: null, createdAt: '', updatedAt: '' }
  const deploy = { id: 'D', version: 1, status: 'ready' as const, fileCount: 2, totalBytes: 10, source: 'web' as const, createdAt: '' }
  const onAgain = vi.fn()
  renderApp(<ResultCard site={site} deploy={deploy} warnings={['No index.html at the top level.']} onAgain={onAgain} />)
  expect(screen.getByRole('status', { name: /warning/i })).toHaveTextContent(/index\.html/)
  expect(screen.getByText('2 files, 10 B')).toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: /deploy another/i }))
  expect(onAgain).toHaveBeenCalled()
})

// The live card is unchanged, which is the other half of the branch: a published deploy still gets
// the address, Open and Copy, and says nothing about drafts.
test('a live deploy is not described as a draft', () => {
  renderApp(<ResultCard site={site} deploy={deploy} warnings={[]} onAgain={vi.fn()} />)
  expect(screen.getByText('Live')).toBeInTheDocument()
  expect(screen.queryByText(/draft/i)).not.toBeInTheDocument()
  expect(screen.getByRole('link', { name: /open in a new tab/i })).toBeInTheDocument()
})
