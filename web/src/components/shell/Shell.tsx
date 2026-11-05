import { useMemo, useState, type ReactNode } from 'react'
import type { Instance, User } from '../../api/types'
import { useKey } from '../../hooks/useKey'
import { SidebarContext } from '../../hooks/useSidebar'
import { booleanCodec, useStored } from '../../hooks/useStored'
import type { Meter } from '../../lib/usage'
import Banner from '../Banner'
import Header from './Header'
import type { PageKey } from './pages'
import Sidebar from './Sidebar'

/**
 * SidebarProvider holds whether the sidebar is the full 256px or the 56px icon rail, remembered per
 * person, and whether the phone sheet is open, which is never remembered. cmd+B and ctrl+B toggle
 * the first, from anywhere.
 */
export function SidebarProvider({ children }: { children: ReactNode }) {
  const [open, setOpen] = useStored<boolean>('od.sidebar', true, booleanCodec)
  const [mobileOpen, setMobileOpen] = useState(false)
  const value = useMemo(() => ({ open, toggle: () => setOpen(!open), mobileOpen, setMobileOpen }), [open, setOpen, mobileOpen])
  useKey(
    'b',
    (e) => {
      e.preventDefault()
      setOpen(!open)
    },
    { meta: true },
  )
  return <SidebarContext.Provider value={value}>{children}</SidebarContext.Provider>
}

/**
 * Shell is the frame around every page: the sidebar on the left, the sticky header, the open-access
 * banner when the instance has no sign-in, and the page region. The counts and the usage come from
 * the whole listings App reads once for every page.
 */
export default function Shell({
  me,
  instance,
  counts,
  usage,
  crumbs,
  headerRight,
  children,
}: {
  me: User
  instance: Instance
  counts: Partial<Record<PageKey, number>>
  usage: { drops: Meter; storage: Meter }
  crumbs: string[]
  headerRight?: ReactNode
  children: ReactNode
}) {
  return (
    <div className="flex min-h-svh w-full">
      <Sidebar me={me} instance={instance} counts={counts} usage={usage} />
      <main className="relative flex min-h-svh w-full min-w-0 flex-1 flex-col bg-background">
        <Header crumbs={crumbs} right={headerRight} />
        {instance.authProvider === 'none' && <Banner />}
        <div className="mx-auto w-full max-w-[1440px] flex-1 px-4 pt-6 pb-16 md:px-8 md:pt-8">{children}</div>
      </main>
    </div>
  )
}
