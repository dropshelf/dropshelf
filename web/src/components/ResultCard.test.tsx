import { act, fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, test, vi } from 'vitest'
import type { Deploy, Site } from '../api/types'
import ResultCard from './ResultCard'

const site: Site = { slug: 'lunch', url: 'https://lunch.drop.example.com', owner: { id: 'A', email: 'a', name: 'A' }, retention: '7d', expiresAt: '2026-09-14T12:00:00Z', currentDeploy: null, createdAt: '', updatedAt: '' }
const deploy: Deploy = { id: 'D', status: 'live', fileCount: 12, totalBytes: 183422, source: 'web', createdAt: '' }

afterEach(() => vi.unstubAllGlobals())

test('shows the URL, opens in a new tab, copies, lists warnings', async () => {
  const writeText = vi.fn(async () => {})
  vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText } })
  const onAgain = vi.fn()
  render(<ResultCard site={site} deploy={deploy} warnings={['No index.html at the top level.']} onAgain={onAgain} />)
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
  render(<ResultCard site={site} deploy={deploy} warnings={[]} onAgain={vi.fn()} />)
  await userEvent.click(screen.getByRole('button', { name: /copy/i }))
  expect(await screen.findByRole('button', { name: /copy did not work/i })).toBeInTheDocument()
  expect(screen.getByText(site.url)).toBeInTheDocument()
})

// Not every context has a clipboard at all: the API is missing outside a secure context.
test('a browser with no clipboard API does not throw', async () => {
  vi.stubGlobal('navigator', { ...navigator, clipboard: undefined })
  render(<ResultCard site={site} deploy={deploy} warnings={[]} onAgain={vi.fn()} />)
  await userEvent.click(screen.getByRole('button', { name: /copy/i }))
  expect(await screen.findByRole('button', { name: /copy did not work/i })).toBeInTheDocument()
})

// Each copy is its own piece of feedback, so the two seconds start again from the click that earned
// them rather than running out on a clock the first copy started.
test('a second copy restarts the two-second label', async () => {
  vi.useFakeTimers()
  try {
    vi.stubGlobal('navigator', { ...navigator, clipboard: { writeText: vi.fn(async () => {}) } })
    render(<ResultCard site={site} deploy={deploy} warnings={[]} onAgain={vi.fn()} />)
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
  render(<ResultCard site={site} deploy={{ ...deploy, fileCount: 1, totalBytes: 4 }} warnings={[]} onAgain={vi.fn()} />)
  expect(screen.getByText('1 file, 4 B')).toBeInTheDocument()
  expect(screen.queryByRole('status')).not.toBeInTheDocument()
})
