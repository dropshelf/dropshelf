import { AlertCircle, Ban, Check, EyeOff, Lock, Search, Shield, X } from 'lucide-react'
import type { ReactNode } from 'react'
import type { Visibility } from '../../api/types'
import { barAction, barShell } from './words'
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
          <p aria-hidden="true" className="mr-2 text-sm font-semibold">
            {said}
          </p>
          {children}
          <button type="button" aria-label="Clear selection" title="Clear selection (Esc)" onClick={onClear} className={cn(barAction, 'ml-1 px-1.5')}>
            <X aria-hidden="true" />
          </button>
        </div>
      )}
    </>
  )
}

/**
 * Notice is what the last action did: a live region that takes no room while it is empty, with a
 * check and the sentence in the brand tint once there is one. A refusal goes in its own alert beside
 * it, so the two never share a region that changes its role; an alert is announced as it appears.
 */
export function Notice({ text, alert, className }: { text?: string; alert?: string; className?: string }) {
  return (
    <>
      <p role="status" className={cn('flex items-start gap-2 rounded-card text-sm', text && 'border border-accent-line bg-accent-soft px-3 py-2.5', text ? className : 'm-0')}>
        {text && (
          <>
            <Check className="mt-0.5 size-4 shrink-0 text-brand" aria-hidden="true" />
            <span>{text}</span>
          </>
        )}
      </p>
      {alert && (
        <p role="alert" className={cn('flex items-start gap-2 rounded-card border border-danger-line bg-danger-soft px-3 py-2.5 text-sm text-danger', className)}>
          <AlertCircle className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
          <span>{alert}</span>
        </p>
      )}
    </>
  )
}

/** SearchField is a toolbar's search: the magnifier inside a 32px field, named by its placeholder. */
export function SearchField({ label, value, onChange, className }: { label: string; value: string; onChange: (v: string) => void; className?: string }) {
  return (
    <div role="search" className={cn('relative', className)}>
      <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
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

/** Facts is an overlay's facts list: a label column and its value, one fact per line. */
export function Facts({ label, children }: { label: string; children: ReactNode }) {
  return (
    <dl aria-label={label} className="m-0 text-sm">
      {children}
    </dl>
  )
}

export function Fact({ term, children }: { term: string; children: ReactNode }) {
  return (
    <div className="grid grid-cols-[160px_minmax(0,1fr)] gap-x-4 gap-y-1 border-t py-3 first:border-t-0 first:pt-0 max-[560px]:grid-cols-1">
      <dt className="text-muted-foreground">{term}</dt>
      <dd className="m-0 min-w-0">{children}</dd>
    </div>
  )
}

/** Section is an overlay's section: a heading at 16px, its help line, then its content. */
export function Section({ id, title, help, children }: { id: string; title: string; help?: ReactNode; children: ReactNode }) {
  return (
    <section aria-labelledby={id} className="border-t pt-5">
      <h3 id={id} className="text-base leading-6 font-semibold">
        {title}
      </h3>
      {help && <p className="mt-1 mb-3 max-w-[64ch] text-sm text-muted-foreground">{help}</p>}
      {children}
    </section>
  )
}

/** Question is the foot of an overlay turned into its question: the bold line, then what follows. */
export function Question({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="mb-3 text-sm">
      <p className="font-semibold">{title}</p>
      <p className="mt-1 text-muted-foreground">{children}</p>
    </div>
  )
}

/** RoleChip is a member's role: Admin in the brand tint with its shield, Member as plain text. */
export function RoleChip({ admin }: { admin: boolean }) {
  if (!admin) return <span>Member</span>
  return (
    <span className="inline-flex h-[22px] items-center gap-1 rounded-full border border-accent-line bg-accent-soft px-2 text-xs font-semibold whitespace-nowrap text-brand-strong">
      <Shield className="size-[13px]" aria-hidden="true" />
      Admin
    </span>
  )
}

/** StateWord is a member's state: Disabled as a neutral chip with the ban icon, Active as muted text. */
export function StateWord({ disabled }: { disabled: boolean }) {
  if (!disabled) return <span className="text-muted-foreground">Active</span>
  return (
    <span className="inline-flex h-[22px] items-center gap-1 rounded-full border bg-muted px-2 text-xs font-semibold whitespace-nowrap text-foreground">
      <Ban className="size-[13px]" aria-hidden="true" />
      Disabled
    </span>
  )
}

/** YouTag follows your own name. */
export function YouTag() {
  return <span className="ml-1.5 shrink-0 text-xs font-medium text-muted-foreground">You</span>
}

const visWords: Record<Visibility, string> = { public: 'Public', restricted: 'Restricted', private: 'Private' }

/** WhoCanView is a drop's visibility in the system's words: a lock for Restricted, an eye struck through for Private. */
export function WhoCanView({ visibility }: { visibility: Visibility }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      {visibility === 'restricted' && <Lock className="size-3.5 shrink-0" aria-hidden="true" />}
      {visibility === 'private' && <EyeOff className="size-3.5 shrink-0" aria-hidden="true" />}
      {visWords[visibility]}
    </span>
  )
}

