import { PanelLeft } from 'lucide-react'
import { Fragment, type ReactNode } from 'react'
import { useSidebar } from '../../hooks/useSidebar'
import Tooltip from '../ui/Tooltip'
import NotificationBell from './NotificationBell'

/**
 * Header is the sticky 64px bar over the page: the sidebar trigger on phones, a rule, the breadcrumb,
 * and on the right the notification bell and whatever the shell slots in (the Connect button). The
 * theme choice lives in the account menu. From 768px up the sidebar's own notch is its toggle, so the
 * trigger here is for the phone sheet alone (design system 1.15.0).
 */
export default function Header({ crumbs, right }: { crumbs: string[]; right?: ReactNode }) {
  const { open, toggle, setMobileOpen } = useSidebar()
  return (
    <header className="sticky top-0 z-20 flex h-16 shrink-0 items-center gap-3 border-b bg-card px-4 md:px-6">
      <Tooltip label="Toggle sidebar" side="bottom">
        <button
          type="button"
          aria-label="Toggle sidebar"
          aria-controls="sidebar"
          aria-expanded={open}
          onClick={() => {
            // Below md the rail is hidden and the sheet is the sidebar; the matchMedia check keeps
            // one button for both without a resize listener.
            if (typeof matchMedia === 'function' && matchMedia('(max-width: 767px)').matches) setMobileOpen(true)
            else toggle()
          }}
          className="grid size-9 place-items-center rounded-md text-muted-foreground hover:bg-muted hover:text-foreground focus-ring md:hidden"
        >
          <PanelLeft aria-hidden="true" className="size-4" />
        </button>
      </Tooltip>
      <div role="none" className="hidden h-5 w-px shrink-0 bg-border sm:block md:hidden" />
      <nav aria-label="Breadcrumb" className="hidden min-w-0 sm:block">
        <ol className="flex items-center gap-1.5 text-sm text-muted-foreground">
          {crumbs.map((c, i) => (
            <Fragment key={`${i}-${c}`}>
              {i > 0 && (
                <li aria-hidden="true" className="text-border">
                  /
                </li>
              )}
              <li className={i === crumbs.length - 1 ? 'truncate font-medium text-foreground' : 'truncate'} aria-current={i === crumbs.length - 1 ? 'page' : undefined}>
                {c}
              </li>
            </Fragment>
          ))}
        </ol>
      </nav>
      <div className="ml-auto flex items-center gap-2">
        <NotificationBell />
        {right}
      </div>
    </header>
  )
}
