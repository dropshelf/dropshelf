import * as Popover from '@radix-ui/react-popover'
import { Calendar, ChevronLeft, ChevronRight } from 'lucide-react'
import { useRef, useState } from 'react'
import { DayPicker, type ChevronProps } from 'react-day-picker'
import { isoDay } from '../../lib/retention'
import { control } from './Input'
import { cn } from './cn'

const fieldDay = new Intl.DateTimeFormat('en-GB', { weekday: 'short', day: 'numeric', month: 'short', year: 'numeric' })

// The calendar's words in British English from the browser's own Intl, rather than a date library
// locale, which would weigh as much again as the calendar: "December 2026", "Mo", and each day as
// "Thursday, 17 December 2026" with ", selected" or "Today, " as the library would say it.
const monthYear = new Intl.DateTimeFormat('en-GB', { month: 'long', year: 'numeric' })
const weekday = new Intl.DateTimeFormat('en-GB', { weekday: 'long' })
const dayMonthYear = new Intl.DateTimeFormat('en-GB', { day: 'numeric', month: 'long', year: 'numeric' })
const fullDay = (d: Date) => `${weekday.format(d)}, ${dayMonthYear.format(d)}`
const words = {
  formatters: {
    formatCaption: (month: Date) => monthYear.format(month),
    formatWeekdayName: (d: Date) => weekday.format(d).slice(0, 2),
  },
  labels: {
    labelGrid: (month: Date) => monthYear.format(month),
    labelWeekday: (d: Date) => weekday.format(d),
    labelDayButton: (d: Date, m: { today?: boolean; selected?: boolean }) => `${m.today ? 'Today, ' : ''}${fullDay(d)}${m.selected ? ', selected' : ''}`,
  },
}

/** dayOf reads a "2026-12-17" in the reader's own calendar, or nothing for anything else. */
function dayOf(iso: string | undefined): Date | undefined {
  if (!iso || !/^\d{4}-\d{2}-\d{2}$/.test(iso)) return undefined
  const [y, m, d] = iso.split('-').map(Number)
  return new Date(y, m - 1, d)
}

function Chevron({ orientation }: ChevronProps) {
  return orientation === 'left' ? <ChevronLeft aria-hidden="true" className="size-4" /> : <ChevronRight aria-hidden="true" className="size-4" />
}

const navButton =
  'grid size-8 cursor-pointer place-items-center rounded-md text-text-muted transition-colors duration-[120ms] hover:bg-hover hover:text-text focus-ring disabled:pointer-events-none disabled:opacity-40'

/**
 * DatePicker is a field that picks one day (design-system.html, Fields: date): the day in words
 * ("Thu 17 Dec 2026") with the calendar icon, opening the app's own month calendar under it rather
 * than the browser's. Weeks start on Monday. Days before min or after max are faint and cannot be
 * picked, and the months beyond them cannot be reached. Picking a day closes it; Esc or a click
 * outside closes it unchanged. The arrow keys move by day and week, Page Up and Page Down by month.
 *
 * Values are "2026-12-17" in the reader's own calendar, as a date input's were, so callers keep
 * isoDay and daysUntil. Its name is the label then the day ("Last day online: Thu 17 Dec 2026"); a
 * label element pointing at id still focuses it on a click.
 */
export default function DatePicker({
  id,
  label,
  value,
  min,
  max,
  onChange,
  className,
  'aria-describedby': describedBy,
}: {
  id?: string
  label: string
  value: string
  min?: string
  max?: string
  onChange: (iso: string) => void
  className?: string
  'aria-describedby'?: string
}) {
  const [open, setOpen] = useState(false)
  // Inside a dialog the calendar is put in the dialog's own element: a dialog traps the focus, and a
  // calendar left at the end of the page would have the focus pulled back out of it and close at once.
  const field = useRef<HTMLButtonElement>(null)
  const [host, setHost] = useState<HTMLElement | null>(null)
  const day = dayOf(value)
  const from = dayOf(min)
  const to = dayOf(max)
  const shown = day ? fieldDay.format(day).replace(/,/g, '') : 'Pick a day'
  return (
    <Popover.Root
      open={open}
      onOpenChange={(o) => {
        if (o) setHost(field.current?.closest<HTMLElement>('[role="dialog"]') ?? null)
        setOpen(o)
      }}
    >
      <Popover.Trigger
        ref={field}
        id={id}
        type="button"
        aria-label={`${label}: ${shown}`}
        aria-describedby={describedBy}
        className={cn(
          control,
          'inline-flex h-8 cursor-pointer items-center justify-between gap-2 px-2.5 text-left text-label tabular-nums data-[state=open]:border-focus data-[state=open]:shadow-[0_0_0_3px_color-mix(in_srgb,var(--focus)_22%,transparent)]',
          className,
        )}
      >
        <span className={cn('truncate', !day && 'text-faint')}>{shown}</span>
        <Calendar aria-hidden="true" className="size-[15px] shrink-0 text-text-muted" />
      </Popover.Trigger>
      <Popover.Portal container={host ?? undefined}>
        <Popover.Content
          aria-label={label}
          align="start"
          sideOffset={4}
          collisionPadding={8}
          className="z-50 rounded-card bg-raised p-2.5 text-text shadow-e3 data-[state=closed]:animate-out data-[state=closed]:fade-out data-[state=open]:animate-in data-[state=open]:fade-in"
        >
          <DayPicker
            mode="single"
            selected={day}
            onSelect={(d) => {
              if (!d) return
              onChange(isoDay(d))
              setOpen(false)
            }}
            defaultMonth={day ?? from}
            startMonth={from}
            endMonth={to}
            disabled={[...(from ? [{ before: from }] : []), ...(to ? [{ after: to }] : [])]}
            formatters={words.formatters}
            labels={words.labels}
            weekStartsOn={1}
            showOutsideDays
            // The calendar was just opened by the reader, so the focus goes to the chosen day in it, as
            // a date grid's keyboard pattern asks; it never moves on its own on page load.
            // eslint-disable-next-line jsx-a11y/no-autofocus
            autoFocus
            components={{ Chevron }}
            classNames={{
              root: 'text-label',
              months: 'relative',
              month: 'grid gap-1.5',
              month_caption: 'flex h-8 items-center pl-2',
              caption_label: 'font-semibold',
              nav: 'absolute top-0 right-0 z-10 flex gap-0.5',
              button_previous: navButton,
              button_next: navButton,
              month_grid: 'border-collapse',
              weekday: 'h-7 w-9 text-xs font-medium text-faint',
              day: 'p-0 text-center',
              day_button:
                'grid size-9 cursor-pointer place-items-center rounded-md tabular-nums transition-colors duration-[120ms] hover:bg-hover focus-ring disabled:cursor-not-allowed disabled:hover:bg-transparent',
              today: 'font-semibold text-accent-text',
              selected: '[&>button]:bg-accent [&>button]:font-semibold [&>button]:text-accent-fg [&>button]:hover:bg-accent-hover',
              outside: 'text-faint',
              disabled: 'text-faint opacity-50',
            }}
          />
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  )
}
