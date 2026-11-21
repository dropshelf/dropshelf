import { AlertCircle, AlertTriangle, Database, Server } from 'lucide-react'
import type { ReactNode } from 'react'
import Button from '../ui/Button'
import { cn } from '../ui/cn'

/** EmptyState is the design system's empty state: dashed card, a round icon, a title, a help line and an action. */
export function EmptyState({ icon, title, help, action, compact = false }: { icon: ReactNode; title: string; help?: string; action?: ReactNode; compact?: boolean }) {
  return (
    <div className={cn('grid place-items-center gap-2 border border-dashed border-input text-center', compact ? 'rounded-card p-6' : 'rounded-card p-10')}>
      <span className="grid size-10 place-items-center rounded-full bg-accent-soft text-brand [&_svg]:size-5">{icon}</span>
      <p className="text-base font-semibold">{title}</p>
      {help && <p className="max-w-md text-sm text-muted-foreground">{help}</p>}
      {action && <div className="mt-1">{action}</div>}
    </div>
  )
}

/** LoadFailed is the admin danger card for a read that failed, with Try again. */
export function LoadFailed({ what, detail, onRetry }: { what: string; detail?: string; onRetry: () => void }) {
  return (
    <div className="space-y-2 rounded-card border border-danger-line bg-danger-soft p-4">
      <p role="alert" className="text-sm text-danger">
        {what} {detail}
      </p>
      <Button variant="outline" onClick={onRetry}>
        Try again
      </Button>
    </div>
  )
}

/** SkeletonRows is a list's loading state: a status for screen readers and still bars. */
export function SkeletonRows({ label, rows }: { label: string; rows: number }) {
  return (
    <div className="space-y-2">
      <p role="status" className="sr-only">
        {label}
      </p>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} aria-hidden="true" className="h-[52px] rounded-card bg-muted" />
      ))}
    </div>
  )
}

/** Note is a tinted note: a warning (triangle) or a danger alert (circle). */
export function Note({ tone, role, children, className }: { tone: 'warning' | 'danger'; role?: 'alert' | 'status'; children: ReactNode; className?: string }) {
  const Icon = tone === 'warning' ? AlertTriangle : AlertCircle
  return (
    <div
      role={role}
      tabIndex={role === 'alert' ? -1 : undefined}
      className={cn(
        'flex gap-2 rounded-card border p-3 text-sm outline-none',
        tone === 'warning' ? 'border-warning-line bg-warning-soft text-warning' : 'border-danger-line bg-danger-soft text-danger',
        className,
      )}
    >
      <Icon className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
      <div className="min-w-0 space-y-1">{children}</div>
    </div>
  )
}

/** FieldError is an error under a field, tied to it by id. */
export function FieldError({ id, children }: { id: string; children: ReactNode }) {
  return (
    <p id={id} className="flex items-center gap-1 text-xs text-danger">
      <AlertCircle className="size-3.5 shrink-0" aria-hidden="true" />
      {children}
    </p>
  )
}


/**
 * KindTile is a source's kind as its icon: a database or an MCP server. It is always beside the
 * kind's word or under a heading that says it, so the kind is never told by the picture alone.
 */
export function KindTile({ kind, size = 'sm' }: { kind: string; size?: 'sm' | 'lg' }) {
  const Icon = kind === 'mcp' ? Server : Database
  return (
    <span aria-hidden="true" className={cn('grid shrink-0 place-items-center rounded-md border bg-subtle text-muted-foreground', size === 'lg' ? 'size-10 [&_svg]:size-5' : 'size-6 [&_svg]:size-3.5')}>
      <Icon />
    </span>
  )
}
