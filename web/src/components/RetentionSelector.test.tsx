import { useState } from 'react'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import RetentionSelector from './RetentionSelector'
import { dateFormat } from '../lib/retention'

const rules = { default: '7d', presets: ['1d', '7d', '30d'], maxCustom: '90d', allowForever: true }
const from = new Date('2026-09-07T12:00:00Z')

// The expected preview is built with the component's own formatter rather than written out, because
// the formatter has no timezone of its own: it renders the reader's, and an assertion on "14 Sept"
// would fail on a machine east of UTC+12 while the component was right.
const expires = (iso: string) => `Online until ${dateFormat.format(new Date(iso))}`

test('renders presets as radios, custom days and forever, and previews the expiry', async () => {
  const onChange = vi.fn()
  const { rerender } = render(<RetentionSelector value="7d" onChange={onChange} rules={rules} from={from} />)
  expect(screen.getByRole('radio', { name: '1 day' })).toBeInTheDocument()
  expect(screen.getByRole('radio', { name: '7 days' })).toBeChecked()
  expect(screen.getByRole('radio', { name: '30 days' })).toBeInTheDocument()
  expect(screen.getByRole('radio', { name: 'Forever' })).toBeInTheDocument()
  expect(screen.getByText(expires('2026-09-14T12:00:00Z'))).toBeInTheDocument()

  await userEvent.click(screen.getByRole('radio', { name: 'Forever' }))
  expect(onChange).toHaveBeenLastCalledWith('forever')
  rerender(<RetentionSelector value="forever" onChange={onChange} rules={rules} from={from} />)
  expect(screen.getByText('Stays online until you delete it')).toBeInTheDocument()

  await userEvent.click(screen.getByRole('radio', { name: 'Custom' }))
  const days = screen.getByRole('spinbutton', { name: /days/i })
  expect(days).toHaveAttribute('max', '90')
  await userEvent.clear(days)
  await userEvent.type(days, '45')
  expect(onChange).toHaveBeenLastCalledWith('45d')
})

test('custom is clamped to the instance maximum and forever is hidden when disallowed', async () => {
  const onChange = vi.fn()
  render(<RetentionSelector value="45d" onChange={onChange} rules={{ ...rules, allowForever: false }} from={from} />)
  expect(screen.queryByRole('radio', { name: 'Forever' })).not.toBeInTheDocument()
  expect(screen.getByRole('radio', { name: 'Custom' })).toBeChecked()
  const days = screen.getByRole('spinbutton', { name: /days/i })
  await userEvent.clear(days)
  await userEvent.type(days, '400')
  expect(onChange).toHaveBeenLastCalledWith('90d')
  // The field shows what was accepted, not what was typed, so the clamp is visible and not a silent
  // disagreement between the number on screen and the retention the form would send.
  expect(days).toHaveValue(90)
})

// The days field has to stay open while a number that happens to equal a preset is being typed:
// "7" on the way to "70" is the reachable case, and a field that closed on the way through would
// take the reader's cursor with it.
test('typing a number that matches a preset keeps the custom field open', async () => {
  function Host() {
    const [value, setValue] = useState('45d')
    return (
      <>
        <RetentionSelector value={value} onChange={setValue} rules={rules} from={from} />
        <p>{`value ${value}`}</p>
      </>
    )
  }
  render(<Host />)
  const days = screen.getByRole('spinbutton', { name: /days/i })
  await userEvent.clear(days)
  await userEvent.type(days, '7')
  expect(screen.getByText('value 7d')).toBeInTheDocument()
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(7)
  expect(screen.getByRole('radio', { name: 'Custom' })).toBeChecked()
  await userEvent.type(days, '0')
  expect(screen.getByText('value 70d')).toBeInTheDocument()
})

// Task 8 reuses this selector in a dialog that stays mounted and changes value when another drop is
// opened. An outside change has to move the controls, unlike the reader's own edits above.
test('a value changed from outside moves the selection', () => {
  const onChange = vi.fn()
  const { rerender } = render(<RetentionSelector value="7d" onChange={onChange} rules={rules} from={from} />)
  expect(screen.getByRole('radio', { name: '7 days' })).toBeChecked()
  rerender(<RetentionSelector value="45d" onChange={onChange} rules={rules} from={from} />)
  expect(screen.getByRole('radio', { name: 'Custom' })).toBeChecked()
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(45)
  rerender(<RetentionSelector value="forever" onChange={onChange} rules={rules} from={from} />)
  expect(screen.getByRole('radio', { name: 'Forever' })).toBeChecked()
  expect(screen.queryByRole('spinbutton', { name: /days/i })).not.toBeInTheDocument()
  expect(onChange).not.toHaveBeenCalled()
})

// The reader's own edit is remembered for one reason: the parent echoes it back as a new value, and
// that echo must not undo the edit. The memory has to end there. A marker that outlived its echo
// would go on suppressing real updates, leaving one policy checked while the form submitted another,
// with nothing on screen having visibly changed at the moment Deploy was pressed.
test('a remembered local edit suppresses its own echo and nothing after it', async () => {
  function Host() {
    const [value, setValue] = useState('7d')
    return (
      <>
        <RetentionSelector value={value} onChange={setValue} rules={rules} from={from} />
        <p>{`value ${value}`}</p>
        {['forever', '30d', '45d', '60d'].map((v) => (
          <button key={v} type="button" onClick={() => setValue(v)}>{`push ${v}`}</button>
        ))}
      </>
    )
  }
  // The host mirrors value the way a real parent does, so every local edit produces its own echo,
  // and the buttons stand for the updates that arrive from somewhere else.
  render(<Host />)
  const push = (v: string) => userEvent.click(screen.getByRole('button', { name: `push ${v}` }))
  const editDays = async (n: string) => {
    const days = screen.getByRole('spinbutton', { name: /days/i })
    await userEvent.clear(days)
    await userEvent.type(days, n)
  }

  await userEvent.click(screen.getByRole('radio', { name: 'Custom' }))
  await editDays('45')
  expect(screen.getByText('value 45d')).toBeInTheDocument()
  expect(screen.getByRole('radio', { name: 'Custom' })).toBeChecked()

  await push('forever')
  expect(screen.getByRole('radio', { name: 'Forever' })).toBeChecked()
  // This update repeats the value the reader last asked for, but it is not that edit's echo: the echo
  // was already taken by the forever update before it, so the controls have to move.
  await push('45d')
  expect(screen.getByRole('radio', { name: 'Custom' })).toBeChecked()
  expect(screen.getByRole('radio', { name: 'Forever' })).not.toBeChecked()
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(45)

  // Once more in a row, because a marker that is only refreshed rather than consumed would let the
  // same shape through on the next edit.
  await editDays('60')
  await push('30d')
  expect(screen.getByRole('radio', { name: '30 days' })).toBeChecked()
  await push('60d')
  expect(screen.getByRole('radio', { name: 'Custom' })).toBeChecked()
  expect(screen.getByRole('radio', { name: '30 days' })).not.toBeChecked()
  expect(screen.getByRole('spinbutton', { name: /days/i })).toHaveValue(60)
})

test('every radio carries its own accessible name and both selectors on a page stay separate', () => {
  const { container } = render(
    <>
      <RetentionSelector value="7d" onChange={() => {}} rules={rules} from={from} idPrefix="form" />
      <RetentionSelector value="1d" onChange={() => {}} rules={rules} from={from} idPrefix="dialog" />
    </>,
  )
  // A wrapping label is not enough on its own in every browser, so the name is asserted on the
  // control itself (Task 4 found jsdom accepting a name a real browser did not compute).
  for (const radio of screen.getAllByRole('radio')) expect(radio).toHaveAccessibleName()
  const names = new Set(Array.from(container.querySelectorAll('input[type=radio]'), (r) => r.getAttribute('name')))
  expect(names).toEqual(new Set(['form-retention', 'dialog-retention']))
  // Two groups, so the second selector's 1 day does not unselect the first selector's 7 days.
  expect(screen.getAllByRole('radio', { name: '7 days' })[0]).toBeChecked()
  expect(screen.getAllByRole('radio', { name: '1 day' })[1]).toBeChecked()
})

// A seeded generator, so this is a property test and still exactly the same test on every run. The
// constant is the day it was written; changing it is changing the test.
function rolls(seed: number) {
  let s = seed % 2147483647
  return () => {
    s = (s * 48271) % 2147483647
    return s / 2147483647
  }
}

const presetOf: Record<string, string> = { '1 day': '1d', '7 days': '7d', '30 days': '30d' }

// The invariant this selector exists to hold: what it shows and what it would submit agree. It is
// worth a property test rather than another example because the component has two sources of truth
// to keep in step, the mode it is in and the value its parent holds, and Task 8's dialog is a second
// parent that drives the same pair.
test('what the selector shows and what it would submit always agree', async () => {
  function Host() {
    const [value, setValue] = useState('7d')
    return (
      <>
        <RetentionSelector value={value} onChange={setValue} rules={rules} from={from} idPrefix="p" />
        <p data-testid="submitted">{value}</p>
      </>
    )
  }
  render(<Host />)
  const next = rolls(20260908)

  function agrees(step: number) {
    const submitted = screen.getByTestId('submitted').textContent
    const forever = screen.getByRole<HTMLInputElement>('radio', { name: 'Forever' })
    const days = screen.queryByRole<HTMLInputElement>('spinbutton', { name: /days/i })
    if (forever.checked) {
      expect(submitted, `step ${step}`).toBe('forever')
      return
    }
    if (days) {
      // An empty field is a number on its way in rather than a retention, so the last accepted value
      // stands until there are digits again. Anything else on screen is what would be sent.
      if (days.value !== '') expect(submitted, `step ${step}`).toBe(`${days.value}d`)
      return
    }
    const names = Object.keys(presetOf)
    const checked = names.filter((n) => screen.getByRole<HTMLInputElement>('radio', { name: n }).checked)
    expect(checked, `step ${step}`).toHaveLength(1)
    expect(submitted, `step ${step}`).toBe(presetOf[checked[0]])
  }

  for (let step = 0; step < 40; step++) {
    const roll = next()
    if (roll < 0.4) {
      const names = Object.keys(presetOf)
      await userEvent.click(screen.getByRole('radio', { name: names[Math.floor(next() * names.length)] }))
    } else if (roll < 0.55) {
      await userEvent.click(screen.getByRole('radio', { name: 'Forever' }))
    } else if (roll < 0.7) {
      await userEvent.click(screen.getByRole('radio', { name: 'Custom' }))
    } else {
      const days = screen.queryByRole('spinbutton', { name: /days/i })
      if (days) {
        await userEvent.clear(days)
        await userEvent.type(days, String(1 + Math.floor(next() * 120)))
      }
    }
    agrees(step)
  }
})
