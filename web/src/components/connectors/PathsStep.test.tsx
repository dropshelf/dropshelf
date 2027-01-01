import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { expect, test, vi } from 'vitest'
import type { ScopeEntry } from '../../api/types'
import { pathError, pathsComplete, pathsOf } from '../../lib/httpForm'
import PathsStep from './PathsStep'

type Value = { all: boolean; scope: ScopeEntry[] }

function setup(start: Value) {
  const seen = vi.fn()
  function Host() {
    const [v, setV] = useState(start)
    return (
      <PathsStep
        name="read"
        value={v}
        onChange={(next) => {
          seen(next)
          setV(next)
        }}
      />
    )
  }
  render(<Host />)
  return { last: () => seen.mock.lastCall?.[0] as Value }
}

test('every GET path is the whole of the API with GET; the rows are kept for a change of mind', async () => {
  const { last } = setup({ all: false, scope: [{ method: 'GET', path: '/items' }] })
  expect(screen.getByRole('radio', { name: /^These paths/ })).toBeChecked()
  await userEvent.click(screen.getByRole('radio', { name: /Every GET path/ }))
  expect(last().all).toBe(true)
  expect(screen.queryByRole('group', { name: 'Paths' })).toBeNull()
  expect(pathsComplete(last())).toBe(true)
  expect(screen.getByText(/A POST needs its own path under These paths/)).toBeInTheDocument()
  await userEvent.click(screen.getByRole('radio', { name: /^These paths/ }))
  expect(last()).toEqual({ all: false, scope: [{ method: 'GET', path: '/items' }] })
  expect(screen.getByLabelText('Path 1')).toHaveValue('/items')
})

test('these paths are rows of a method and a path, added and removed', async () => {
  const { last } = setup({ all: true, scope: [] })
  await userEvent.click(screen.getByRole('radio', { name: /^These paths/ }))
  // The first row is there to type in, and the step waits for it.
  expect(last()).toEqual({ all: false, scope: [{ method: 'GET', path: '' }] })
  expect(pathsComplete(last())).toBe(false)
  await userEvent.type(screen.getByLabelText('Path 1'), '/p/*/issues')
  expect(last()).toEqual({ all: false, scope: [{ method: 'GET', path: '/p/*/issues' }] })
  expect(pathsComplete(last())).toBe(true)

  await userEvent.click(screen.getByRole('button', { name: 'Add path' }))
  expect(screen.getByLabelText('Path 2')).toHaveFocus()
  const method = screen.getByLabelText('Path 2 method')
  expect(within(method).getAllByRole('option').map((o) => o.textContent)).toEqual(['GET', 'POST'])
  await userEvent.selectOptions(method, 'POST')
  await userEvent.type(screen.getByLabelText('Path 2'), '/search')
  expect(last().scope).toEqual([{ method: 'GET', path: '/p/*/issues' }, { method: 'POST', path: '/search' }])
  expect(screen.getByText(/POST is for reads an API takes as a POST/)).toBeInTheDocument()

  await userEvent.click(screen.getByRole('button', { name: 'Remove path 1' }))
  expect(last().scope).toEqual([{ method: 'POST', path: '/search' }])
  // The focus goes to a field, never to the next Remove, where a second Enter would take another path.
  expect(screen.getByLabelText('Path 1')).toHaveFocus()
  await userEvent.click(screen.getByRole('button', { name: 'Remove path 1' }))
  expect(last()).toEqual({ all: false, scope: [] })
  expect(pathsComplete(last())).toBe(false)
  expect(screen.getByRole('button', { name: 'Add path' })).toHaveFocus()
})

test('a row that is wrong says so under it, and the step waits', async () => {
  const { last } = setup({ all: false, scope: [{ method: 'GET', path: '' }] })
  await userEvent.type(screen.getByLabelText('Path 1'), 'items')
  expect(screen.getByText('A path starts with /.')).toBeInTheDocument()
  expect(screen.getByLabelText('Path 1')).toHaveAttribute('aria-invalid', 'true')
  expect(pathsComplete(last())).toBe(false)
  await userEvent.clear(screen.getByLabelText('Path 1'))
  await userEvent.type(screen.getByLabelText('Path 1'), '/a/**/b')
  expect(screen.getByText('** goes at the end.')).toBeInTheDocument()
})

test('what is wrong with a path, as the server would refuse it', () => {
  expect(pathError('')).toBe('')
  expect(pathError('/items')).toBe('')
  expect(pathError('/repos/*/issues/**')).toBe('')
  expect(pathError('/')).toBe('')
  expect(pathError('items')).toBe('A path starts with /.')
  expect(pathError('/a/**/b')).toBe('** goes at the end.')
  expect(pathError('/a/b*')).toBe('* stands for a whole part of a path, between two slashes.')
  expect(pathError('/a?x=1')).toBe('A path has no query string: a call adds its own.')
  expect(pathError('/a#b')).toBe('A path has no # part.')
  expect(pathError('/a//b')).toBe('A path has no empty part.')
  expect(pathError('/a/../b')).toBe('A path has no . or .. part.')
  expect(pathError('/a b')).toBe('A path has no spaces.')
  expect(pathError('/{{id}}')).toBe('Write * for a part a call fills in.')
  // The ways an API's own documentation writes a part that varies.
  expect(pathError('/repos/{owner}/{repo}')).toBe('Write * for a part a call fills in.')
  expect(pathError('/repos/:owner/issues')).toBe('Write * for a part a call fills in.')
  expect(pathError('/v1/things:batchGet')).toBe('')
})

test('the same method and path twice is said once', async () => {
  setup({ all: false, scope: [{ method: 'GET', path: '/items' }, { method: 'GET', path: '/items' }, { method: 'POST', path: '/items' }] })
  expect(screen.getAllByText('This path is here twice.')).toHaveLength(1)
})

test('a row left empty beside a good one is not in the way, and is not sent', () => {
  const v = { all: false, scope: [{ method: 'GET' as const, path: '/items' }, { method: 'GET' as const, path: '' }] }
  expect(pathsComplete(v)).toBe(true)
  expect(pathsOf(v)).toEqual([{ method: 'GET', path: '/items' }])
  expect(pathsComplete({ all: false, scope: [{ method: 'GET', path: '' }] })).toBe(false)
})
