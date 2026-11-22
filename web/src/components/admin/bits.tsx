import { AlertCircle, Building2, Check, Lock, Search, Users, X } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Visibility } from '../../api/types'
import { barAction, barSep, barShell } from './words'
import { DotWord } from '../connectors/bits'
import Badge from '../ui/Badge'
import { Input } from '../ui/Input'
import { cn } from '../ui/cn'

/**
 * SelectionBar is the drops list's selection bar for an admin table (design components/admin.md,
 * Selection): it sticks to the bottom while rows are selected, with the count, the batch actions the
 * caller gives it and Clear selection. The count is said in a live region that stays on the page
 * whether or not anything is selected, so the first selection is announced as well as the next.
 */
export function SelectionBar({ count, noun, plural, children, onClear }: { count: number; noun: string; plural?: string; children: ReactNode; onClear: () => void }) {
  const said = count === 0 ? '' : `${count} ${count === 1 ? noun : (plural ?? `${noun}s`)} selected`
  return (
    <>
      <p role="status" aria-label="Selection count" className="sr-only">
        {said}
      </p>
      {count > 0 && (
        <div role="region" aria-label="Selection" className={barShell}>
          <p aria-hidden="true">{said}</p>
          <span aria-hidden="true" className={barSep} />
          {children}
          <span aria-hidden="true" className={barSep} />
          <button type="button" aria-label="Clear selection" title="Clear selection (Esc)" onClick={onClear} className={cn(barAction, 'px-[7px]')}>
            <X aria-hidden="true" />
          </button>
        </div>
      )}
    </>
  )
}

/**
 * Notice is what the last action did: a live region that takes no room while it is empty, with a
 * check and the sentence on a soft teal fill once there is one, a callout with no border. A refusal
 * goes in its own alert beside it, on a soft red fill, so the two never share a region that changes
 * its role; an alert is announced as it appears.
 */
export function Notice({ text, alert, className }: { text?: string; alert?: string; className?: string }) {
  return (
    <>
      <p role="status" className={cn('flex items-start gap-2.5 rounded-card text-label text-text', text && 'bg-accent-soft px-3.5 py-2.5', text ? className : 'm-0')}>
        {text && (
          <>
            <Check className="mt-0.5 size-4 shrink-0 text-accent-text" aria-hidden="true" />
            <span>{text}</span>
          </>
        )}
      </p>
      {alert && (
        <p role="alert" className={cn('flex items-start gap-2.5 rounded-card bg-danger-soft px-3.5 py-2.5 text-label text-text', className)}>
          <AlertCircle className="mt-0.5 size-4 shrink-0 text-danger" aria-hidden="true" />
          <span>{alert}</span>
        </p>
      )}
    </>
  )
}

/** SearchField is a toolbar's search (v2 .x-search): a faint magnifier inside a 32px field, named by its placeholder. */
export function SearchField({ label, value, onChange, className }: { label: string; value: string; onChange: (v: string) => void; className?: string }) {
  return (
    <div role="search" className={cn('relative', className)}>
      <Search className="pointer-events-none absolute top-1/2 left-2.5 size-[15px] -translate-y-1/2 text-faint" aria-hidden="true" />
      <Input
        type="search"
        aria-label={label}
        placeholder={label}
        autoComplete="off"
        spellCheck={false}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Escape' && value) {
            e.preventDefault()
            onChange('')
          }
        }}
        className="h-8 w-full pl-8"
      />
    </div>
  )
}

/**
 * Facts is a facts list (v2 .facts): a label column on the sunken fill and its value, one fact per
 * line, in a rounded group with a hairline round it. Under 560px each label sits above its value.
 */
export function Facts({ label, children }: { label: string; children: ReactNode }) {
  return (
    <dl aria-label={label} className="m-0 overflow-hidden rounded-card text-label shadow-[0_0_0_1px_var(--line)]">
      {children}
    </dl>
  )
}

export function Fact({ term, children }: { term: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[180px_minmax(0,1fr)] border-t border-line first:border-t-0 max-[560px]:grid-cols-1">
      <dt className="bg-sunken px-3.5 py-2.5 text-text-muted max-[560px]:pb-1">{term}</dt>
      <dd className="m-0 min-w-0 px-3.5 py-2.5 max-[560px]:pt-1">{children}</dd>
    </div>
  )
}

/** Section is an overlay's section: a heading at 16px, its help line, then its content. */
export function Section({ id, title, help, children }: { id: string; title: string; help?: ReactNode; children: ReactNode }) {
  return (
    <section aria-labelledby={id} className="border-t border-line pt-5">
      <h3 id={id} className="text-base leading-6 font-semibold">
        {title}
      </h3>
      {help && <p className="mt-1 mb-3 max-w-[64ch] text-label text-text-muted">{help}</p>}
      {children}
    </section>
  )
}

/** Question is the foot of an overlay turned into its question: the bold line, then what follows. */
export function Question({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="mb-3 text-label">
      <p className="font-semibold">{title}</p>
      <p className="mt-1 text-text-muted">{children}</p>
    </div>
  )
}

/** RoleChip is a member's role: Admin as a teal status, Member as plain meta text. */
export function RoleChip({ admin }: { admin: boolean }) {
  if (!admin) return <span className="text-xs text-text-muted">Member</span>
  return <Badge tone="accent">Admin</Badge>
}

/** StateWord is a member's state as a dot and a word: Active in green, Disabled with a hollow dot. */
export function StateWord({ disabled }: { disabled: boolean }) {
  return disabled ? <DotWord tone="off">Disabled</DotWord> : <DotWord tone="success">Active</DotWord>
}

/** YouTag follows your own name. */
export function YouTag() {
  return <span className="ml-1.5 shrink-0 text-xs font-normal text-text-muted">You</span>
}

// The API's public is shown as Organization: everyone signed in to the organization can view it.
const visWords: Record<Visibility, { word: string; Icon: typeof Lock }> = {
  public: { word: 'Organization', Icon: Building2 },
  restricted: { word: 'Restricted', Icon: Users },
  private: { word: 'Private', Icon: Lock },
}

/** WhoCanView is a drop's visibility in the system's words and icons: a building, two people, a lock. */
export function WhoCanView({ visibility }: { visibility: Visibility }) {
  const { word, Icon } = visWords[visibility]
  return (
    <span className="inline-flex items-center gap-1.5">
      <Icon className="size-3.5 shrink-0 text-text-muted" aria-hidden="true" />
      {word}
    </span>
  )
}
