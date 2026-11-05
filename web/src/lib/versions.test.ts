import { expect, test } from 'vitest'
import type { Version } from '../api/types'
import { drop } from '../test/fixtures'
import { waitingVersion } from './versions'

const v = (version: number, status: Version['status'], live = false): Version => ({
  id: `D${version}`, version, status, live, fileCount: 1, totalBytes: 1, source: 'web', createdAt: '2026-09-01T10:00:00Z',
  createdBy: { id: 'A', email: 'a@example.com', name: 'A' }, purged: false, previewUrl: `https://v${version}--a.preview.example.com`,
})

// The viewer asks the drop which version waits, as every card does, so the two never disagree: a
// newer ready version the server leaves out (one being purged) is not offered here either.
test('the waiting version is the one the drop names, found in the versions list', () => {
  const versions = [v(4, 'ready'), v(2, 'ready'), v(1, 'live', true)]
  expect(waitingVersion(drop('a', { waitingVersion: { id: 'D2', version: 2 } }), versions)?.id).toBe('D2')
  expect(waitingVersion(drop('a', { waitingVersion: null }), versions)).toBeNull()
  expect(waitingVersion(drop('a', { waitingVersion: { id: 'D9', version: 9 } }), versions), 'not in the list yet').toBeNull()
})
