import { Layers } from 'lucide-react'
import { Link, NavLink } from 'react-router'
import type { Instance, User } from '../../api/types'
import { useSidebar } from '../../hooks/useSidebar'
import { usageWords, type Meter } from '../../lib/usage'
import { cn } from '../ui/cn'
import Sheet from '../ui/Sheet'
import Tooltip from '../ui/Tooltip'
import AccountMenu from './AccountMenu'
import { PAGE_KEYS, PAGES, type PageKey } from './pages'
import UsageCard from './UsageCard'

type Props = { me: User; instance: Instance; counts: Partial<Record<PageKey, number>>; usage: { drops: Meter; storage: Meter } }

/** Mark is the product mark: a rounded square in the primary fill with the drop glyph. */
function Mark() {
  return (
    <span aria-hidden="true" className="grid size-8 shrink-0 place-items-center rounded-md bg-primary text-primary-foreground">
      <svg viewBox="0 0 24 24" className="size-5" fill="none" stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeLinejoin="round">
        <path d="M12 2.5 5.5 11a7 7 0 1 0 13 0Z" />
      </svg>
    </span>
  )
}

// The one row style every item in the sidebar shares: 40px, the muted text, the accent fill on
// hover, the pressed fill, an inset focus ring, and the current page in the active tint with the
// brand text and a 3px bar on the left.
const row =
  'relative flex h-10 w-full items-center gap-3 rounded-sm px-2 text-left text-label font-medium text-muted-foreground outline-none transition-colors duration-[120ms] hover:bg-sidebar-accent hover:text-foreground active:bg-pressed focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:ring-inset aria-[current=page]:bg-accent-soft aria-[current=page]:text-brand-strong aria-[current=page]:before:absolute aria-[current=page]:before:inset-y-2 aria-[current=page]:before:left-0 aria-[current=page]:before:w-[3px] aria-[current=page]:before:rounded-r aria-[current=page]:before:bg-ring [&_svg]:size-5 [&_svg]:shrink-0 aria-[current=page]:[&_svg]:text-brand'

/**
 * Body is the sidebar's contents, shared by the desktop aside and the phone sheet. collapsed hides
 * the labels, the counts and the usage card, and puts "Label · count" in a tooltip to the right of
 * each icon; the accessible names never change.
 */
function Body({ me, instance, counts, usage, collapsed, mobile, onNavigate }: Props & { collapsed: boolean; mobile: boolean; onNavigate?: () => void }) {
  const tip = (label: string, child: React.ReactElement) => (collapsed && !mobile ? <Tooltip label={label} side="right">{child}</Tooltip> : child)
  return (
    <>
      <div className={cn('flex gap-2 border-b border-sidebar-border p-2', collapsed && !mobile ? 'flex-col' : 'items-center')}>
        {/* The mark is a plain link home, not a Browse item: Home is the first item below it, so the
            mark takes no fill on hover and no current mark of its own. */}
        {tip(
          'DropShelf · home',
          <Link to="/" aria-label="DropShelf, home" onClick={onNavigate} className={cn('flex h-12 min-w-0 flex-1 items-center gap-3 rounded-sm px-2 text-foreground outline-none focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:ring-inset', collapsed && 'justify-center px-1')}>
            <Mark />
            <span className={cn('min-w-0 flex-1 truncate text-base font-bold tracking-[-.01em]', collapsed && 'sr-only')}>DropShelf</span>
          </Link>,
        )}
      </div>
      <nav className="flex min-h-0 flex-1 flex-col gap-2 overflow-auto p-2">
        {/* No visible heading: the pages are the sidebar's one list. "Browse" stays its name. */}
        <ul aria-label="Browse" className="flex flex-col gap-0.5">
          {PAGE_KEYS.map((k) => {
            const page = PAGES[k]
            const count = counts[k]
            const Icon = page.icon
            return (
              <li key={k} className="relative">
                {tip(
                  count === undefined ? page.title : `${page.title} · ${count}`,
                  <NavLink to={page.path} end onClick={onNavigate} className={cn(row, collapsed && 'justify-center px-0')}>
                    <Icon aria-hidden="true" />
                    <span className={cn('min-w-0 flex-1 truncate', collapsed && 'sr-only')}>
                      {page.title}
                      {count !== undefined && <span className="sr-only">, {count}</span>}
                    </span>
                  </NavLink>,
                )}
                {count !== undefined && !collapsed && (
                  <span aria-hidden="true" className="pointer-events-none absolute top-1/2 right-2 -translate-y-1/2 font-mono text-xs tabular-nums text-muted-foreground">
                    {count}
                  </span>
                )}
              </li>
            )
          })}
        </ul>
      </nav>
      <div className="flex flex-col gap-3 p-2">
        {collapsed && !mobile ? (
          <Tooltip label={usageWords(usage)} side="right">
            <button type="button" aria-label={`Usage: ${usageWords(usage)}`} className={cn(row, 'justify-center px-0')}>
              <Layers aria-hidden="true" />
            </button>
          </Tooltip>
        ) : (
          <UsageCard usage={usage} instance={instance} />
        )}
        <AccountMenu me={me} instance={instance} collapsed={collapsed && !mobile} />
      </div>
    </>
  )
}

/**
 * Sidebar is the app's main navigation, built to design/components/sidebar.md: an aside of 256px,
 * 56px collapsed, and a sheet from the left on phones. Header and footer are fixed; only Browse sits
 * in the middle. There is no line above the footer: nothing scrolls under it, and the usage card has
 * its own border.
 */
export default function Sidebar(props: Props) {
  const { open, toggle, mobileOpen, setMobileOpen } = useSidebar()
  return (
    <>
      <div id="sidebar" data-state={open ? 'expanded' : 'collapsed'} className="group peer hidden text-sidebar-foreground md:block">
        <div className={cn('relative transition-[width] duration-200 ease-linear motion-reduce:transition-none', open ? 'w-64' : 'w-14')} />
        <aside
          aria-label="Sidebar"
          data-state={open ? 'expanded' : 'collapsed'}
          className={cn('fixed inset-y-0 left-0 z-30 flex h-svh flex-col border-r border-sidebar-border bg-sidebar transition-[width] duration-200 ease-linear motion-reduce:transition-none', open ? 'w-64' : 'w-14')}
        >
          <Body {...props} collapsed={!open} mobile={false} />
          {/* The rail: a strip over the right edge that toggles on click, with a line on hover. The
              header trigger and cmd+B serve the keyboard and screen readers, so this one is for the
              pointer alone and stays out of the tab order and the accessibility tree. */}
          <button
            type="button"
            tabIndex={-1}
            aria-hidden="true"
            title="Toggle sidebar"
            onClick={toggle}
            className={cn(
              'absolute inset-y-0 -right-2 z-10 w-4 after:absolute after:inset-y-0 after:left-1/2 after:w-0.5 after:-translate-x-1/2 after:transition-colors hover:after:bg-input',
              open ? 'cursor-w-resize' : 'cursor-e-resize',
            )}
          />
        </aside>
      </div>
      <Sheet open={mobileOpen} onOpenChange={setMobileOpen} title="Sidebar" side="left" hideTitle>
        <div className="flex h-full flex-col">
          <Body {...props} collapsed={false} mobile onNavigate={() => setMobileOpen(false)} />
        </div>
      </Sheet>
    </>
  )
}
