import { afterEach, expect, test } from 'vitest'
import { dropSlugOf, forgetSignOut, noteSignOut, readArrival, rememberSession, SESSION_KEY, SIGNED_OUT_KEY } from './arrival'

afterEach(() => {
  localStorage.clear()
  sessionStorage.clear()
})

test('a browser with no flags is a first visit', () => {
  expect(readArrival()).toBe('first')
})

test('an answer from /api/me makes the next 401 a session that ended', () => {
  rememberSession()
  expect(localStorage.getItem(SESSION_KEY)).toBe('true')
  expect(readArrival()).toBe('ended')
})

test('signing out wins over an ended session, and forgets the session so later visits are first visits', () => {
  rememberSession()
  noteSignOut()
  expect(readArrival()).toBe('signedOut')
  forgetSignOut()
  expect(readArrival()).toBe('first')
})

test('signing back in drops a sign-out the screen never showed', () => {
  noteSignOut()
  rememberSession()
  expect(sessionStorage.getItem(SIGNED_OUT_KEY)).toBeNull()
  expect(readArrival()).toBe('ended')
})

test('dropSlugOf reads the drop from its dashboard address, and nothing from any other', () => {
  expect(dropSlugOf('/drops/design-system')).toBe('design-system')
  expect(dropSlugOf('/drops/design-system/update')).toBe('design-system')
  expect(dropSlugOf('/drops/')).toBeNull()
  expect(dropSlugOf('/drops/UPPER')).toBeNull()
  expect(dropSlugOf('/drops/a--b')).toBeNull()
  expect(dropSlugOf('/drops/%E0%A4%A')).toBeNull()
  expect(dropSlugOf('/')).toBeNull()
  expect(dropSlugOf('/users/design-system')).toBeNull()
})
