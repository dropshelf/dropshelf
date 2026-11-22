import { fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, test } from 'vitest'
import { SESSION_KEY, SIGNED_OUT_KEY } from '../lib/arrival'
import SignedOut from './SignedOut'

// SignedOut reads the browser's location, so each test moves jsdom to the address it is about.
const at = (path: string) => window.history.pushState({}, '', path)

afterEach(() => {
  at('/')
  localStorage.clear()
  sessionStorage.clear()
  document.title = ''
})

const signIn = () => screen.getByRole('link', { name: 'Sign in' })
const returnTo = (link: HTMLElement) => new URL(link.getAttribute('href') ?? '', window.location.origin).searchParams.get('return_to')

test('a first visit names Dropshelf in one heading, with the mark, the line and where Sign in goes', () => {
  at('/')
  render(<SignedOut />)
  const headings = screen.getAllByRole('heading')
  expect(headings).toHaveLength(1)
  expect(headings[0]).toHaveTextContent('Sign in to dropshelf')
  expect(headings[0].tagName).toBe('H1')
  expect(screen.getByText('Use your organization’s account to open and share drops.')).toBeInTheDocument()
  expect(screen.getByText('You’ll continue at your organization’s sign-in.')).toBeInTheDocument()
  expect(document.querySelector('svg.logo')).toHaveAttribute('width', '64')
  expect(screen.queryByRole('status')).not.toBeInTheDocument()
  expect(signIn().getAttribute('href')?.startsWith('/auth/login?return_to=')).toBe(true)
  expect(returnTo(signIn())).toBe(`${window.location.origin}/`)
  // The instance's address sits at the foot, from the page's own address.
  expect(screen.getByText(window.location.host)).toBeInTheDocument()
})

test('the tab reads "Sign in · dropshelf" while the screen is up, and gets its old name back after', () => {
  document.title = 'DropShelf'
  const { unmount } = render(<SignedOut />)
  expect(document.title).toBe('Sign in · dropshelf')
  unmount()
  expect(document.title).toBe('DropShelf')
})

test('an address that is a drop shows that drop, names it, and promises the way back to it', () => {
  at('/drops/design-system#versions')
  render(<SignedOut />)
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Sign in to open design-system')
  expect(screen.getByText('You’ll come straight back to it.')).toBeInTheDocument()
  const dest = screen.getByTestId('sign-in-destination')
  expect(dest.querySelector('.drop-picture')).toBeInTheDocument()
  expect(dest).toHaveTextContent(`design-system.${window.location.hostname}`)
  expect(document.querySelector('svg.logo')).not.toBeInTheDocument()
  expect(returnTo(signIn())).toBe(`${window.location.origin}/drops/design-system#versions`)
})

test('the old update address under a drop is that drop too', () => {
  at('/drops/lunch-votes/update')
  render(<SignedOut />)
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Sign in to open lunch-votes')
})

test('an address that could never be a drop gets the plain screen, not a picture of nothing', () => {
  for (const path of ['/drops/Not_A_Slug', '/drops/a--b', '/drops/%E0%A4%A', '/yours']) {
    at(path)
    const { unmount } = render(<SignedOut />)
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Sign in to dropshelf')
    expect(screen.queryByTestId('sign-in-destination')).not.toBeInTheDocument()
    unmount()
  }
})

test('a browser that had a session says the session ended, above the same Sign in', () => {
  localStorage.setItem(SESSION_KEY, 'true')
  render(<SignedOut />)
  expect(screen.getByRole('status')).toHaveTextContent('Your session ended. Sign in again to carry on where you were.')
  expect(signIn()).toBeInTheDocument()
  // Reading it changes nothing: a reload still knows the session ended.
  expect(localStorage.getItem(SESSION_KEY)).toBe('true')
})

test('a sign-out from this tab is said once, then forgotten', () => {
  sessionStorage.setItem(SIGNED_OUT_KEY, 'true')
  const { unmount } = render(<SignedOut />)
  expect(screen.getByRole('status')).toHaveTextContent('You signed out on every device.')
  expect(sessionStorage.getItem(SIGNED_OUT_KEY)).toBeNull()
  unmount()
  render(<SignedOut />)
  expect(screen.queryByRole('status')).not.toBeInTheDocument()
})

test('storage that refuses every access still renders the first visit', () => {
  const original = Object.getOwnPropertyDescriptor(window, 'localStorage')!
  const originalSession = Object.getOwnPropertyDescriptor(window, 'sessionStorage')!
  const refuse = { get: () => { throw new DOMException('denied', 'SecurityError') }, configurable: true }
  Object.defineProperty(window, 'localStorage', refuse)
  Object.defineProperty(window, 'sessionStorage', refuse)
  try {
    render(<SignedOut />)
    expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent('Sign in to dropshelf')
    expect(screen.queryByRole('status')).not.toBeInTheDocument()
  } finally {
    Object.defineProperty(window, 'localStorage', original)
    Object.defineProperty(window, 'sessionStorage', originalSession)
  }
})

test('Sign in says it is opening the sign-in while the browser leaves, and a second click does nothing', () => {
  render(<SignedOut />)
  const link = signIn()
  // The screen's own handler runs at React's root; this one runs after it, notes whether the screen
  // let the browser follow the link, and then stops jsdom, which cannot navigate, from trying.
  const followed: boolean[] = []
  const stop = (e: MouseEvent) => {
    followed.push(!e.defaultPrevented)
    e.preventDefault()
  }
  document.addEventListener('click', stop)
  try {
    fireEvent.click(link)
    expect(link).toHaveTextContent('Opening sign-in…')
    expect(link).toHaveAttribute('aria-disabled', 'true')
    fireEvent.click(link)
    expect(followed).toEqual([true, false])
  } finally {
    document.removeEventListener('click', stop)
  }
})
