import { describe, expect, it } from 'vitest'
import { visibilityNote } from './roles'

describe('visibilityNote', () => {
  it('says who can open a drop for each visibility, private included', () => {
    expect(visibilityNote.private).toBe('Private: only the owner and admins can open it.')
    expect(visibilityNote.restricted).toBe('Restricted: only the people the owner added, and admins, can open it.')
    expect(visibilityNote.public).toBe('Organization: every member can open it.')
  })
})
