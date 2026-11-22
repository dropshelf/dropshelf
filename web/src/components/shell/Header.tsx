import { PanelLeft } from 'lucide-react'
import { Fragment, type ReactNode } from 'react'
import { useSidebar } from '../../hooks/useSidebar'
import Tooltip from '../ui/Tooltip'
import NotificationBell from './NotificationBell'

/**
 * Header is the sticky 60px bar at the top of the content panel (design-system.html, Sidebar and
 * usage): the sidebar trigger on phones, the page's name as the title with its count in mono, and on
 * the right the notification bell, then whatever the shell slots in (Connect agent), with no divider.
 * Inside a drop, the page it came from leads in faint text. The theme choice lives in the account
 * menu; from 768px up the sidebar has its own toggle, so the trigger here is for the phone sheet.
 */
export default function Header({ crumbs, count, right }: { crumbs: string[]; count?: number; right?: ReactNode }) {
  const { open, toggle, setMobileOpen } = useSidebar()
  return (
    <header className="sticky top-0 z-20 flex h-[60px] shrink-0 items-center gap-3 bg-surface pr-3 pl-2 md:rounded-t-card md:pr-5 md:pl-6">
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
          className="grid size-8 place-items-center rounded-md text-text-muted hover:bg-hover hover:text-text focus-ring md:hidden"
        >
          <PanelLeft aria-hidden="true" className="size-4" />
        </button>
      </Tooltip>
      <nav aria-label="Breadcrumb" className="min-w-0">
        <ol className="flex min-w-0 items-baseline gap-2.5 text-xl leading-7 font-semibold tracking-[-.015em] whitespace-nowrap">
          {crumbs.map((c, i) => {
            const last = i === crumbs.length - 1
            return (
              <Fragment key={`${i}-${c}`}>
                {i > 0 && (
                  <li aria-hidden="true" className="-ml-1 font-medium text-faint">
                    /
                  </li>
                )}
                <li className={last ? 'truncate text-text' : 'font-medium text-faint'} aria-current={last ? 'page' : undefined}>
                  {c}
                </li>
              </Fragment>
            )
          })}
          {count !== undefined && (
            <li aria-hidden="true" className="font-mono text-label font-medium tracking-normal text-faint tabular-nums">
              {count}
            </li>
          )}
        </ol>
      </nav>
      <div className="ml-auto flex items-center gap-1.5">
        <NotificationBell />
        {right}
      </div>
    </header>
  )
}
