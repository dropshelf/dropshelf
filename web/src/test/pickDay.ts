import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'

const fullDay = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'long', year: 'numeric' })

/** dayButton finds a day in an open DatePicker by its date ("17 December 2026"), or null. */
export function dayButton(d: Date): HTMLElement | null {
  const name = new RegExp(`, ${fullDay.format(d)}(,|$)`)
  return screen.queryAllByRole('button', { name })[0] ?? null
}

/** pickDay opens the DatePicker named label, goes forward to the day's month and picks the day. */
export async function pickDay(label: string, d: Date) {
  await userEvent.click(screen.getByRole('button', { name: new RegExp(`^${label}:`) }))
  for (let i = 0; i < 24 && !dayButton(d); i++) await userEvent.click(screen.getByRole('button', { name: 'Go to the Next Month' }))
  const day = dayButton(d)
  if (!day) throw new Error(`no day ${fullDay.format(d)} in the calendar`)
  await userEvent.click(day)
}
