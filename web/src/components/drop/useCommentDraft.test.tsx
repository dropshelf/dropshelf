import { act, renderHook } from '@testing-library/react'
import { expect, test } from 'vitest'
import { useCommentDraft } from './useCommentDraft'

const kari = { id: 'K', label: 'Kari' }

function filled() {
  const r = renderHook(({ slug }) => useCommentDraft(slug), { initialProps: { slug: 'lunch' } })
  act(() => {
    r.result.current.setBody('Make March blue @Kari')
    r.result.current.setChangeRequest(true)
    r.result.current.setPicked([kari])
    r.result.current.setReply('C1', 'Half a reply')
  })
  return r
}

test('it holds the text, the toggle, the picked people and reply drafts by comment', () => {
  const d = filled().result.current
  expect(d.body).toBe('Make March blue @Kari')
  expect(d.changeRequest).toBe(true)
  expect(d.picked).toEqual([kari])
  expect(d.replies).toEqual({ C1: 'Half a reply' })
})

test('clear empties the text, the toggle and the picked people and keeps reply drafts', () => {
  const r = filled()
  act(() => r.result.current.clear())
  const d = r.result.current
  expect(d.body).toBe('')
  expect(d.changeRequest).toBe(false)
  expect(d.picked).toEqual([])
  expect(d.replies).toEqual({ C1: 'Half a reply' })
})

test('another drop starts empty', () => {
  const r = filled()
  r.rerender({ slug: 'dinner' })
  const d = r.result.current
  expect(d.body).toBe('')
  expect(d.changeRequest).toBe(false)
  expect(d.picked).toEqual([])
  expect(d.replies).toEqual({})
})

test('clear after a post leaves a draft that has changed since it was sent', () => {
  const r = filled()
  act(() => r.result.current.clear('Something else'))
  expect(r.result.current.body).toBe('Make March blue @Kari')
  expect(r.result.current.picked).toEqual([kari])
  // The sent text is the trimmed one.
  act(() => r.result.current.setBody('  Make March blue @Kari '))
  act(() => r.result.current.clear('Make March blue @Kari'))
  expect(r.result.current.body).toBe('')
  expect(r.result.current.changeRequest).toBe(false)
})

test('a post that lands after more was typed takes the posted words away and keeps the rest', () => {
  const { result } = renderHook(() => useCommentDraft('lunch'))
  act(() => {
    result.current.setBody('Make March blue')
    result.current.setChangeRequest(true)
  })
  act(() => result.current.setBody('Make March blue and April green'))
  act(() => result.current.clear('Make March blue'))
  expect(result.current.body).toBe('and April green')
  // The toggle went with the comment that was posted.
  expect(result.current.changeRequest).toBe(false)
  // Words that no longer start with what was posted are left whole.
  act(() => result.current.setBody('Something else'))
  act(() => result.current.clear('Make March blue'))
  expect(result.current.body).toBe('Something else')
})
