import * as DM from '@radix-ui/react-dropdown-menu'
import { ChevronsUpDown, Info, LogOut, Monitor, Moon, Plug, Shield, Sun, SunMoon, User as UserIcon } from 'lucide-react'
import { useState } from 'react'
import { Link, useLocation } from 'react-router'
import { useConnections } from '../../api/connections'
import type { Instance, User } from '../../api/types'
import { useTheme, type Theme } from '../../hooks/useTheme'
import { noteSignOut } from '../../lib/arrival'
import Avatar from '../ui/Avatar'
import { cn } from '../ui/cn'
import * as Menu from '../ui/Menu'
import { segItem, segTrack } from '../ui/Segmented'
import Tooltip from '../ui/Tooltip'
import WhatCanIDrop from './WhatCanIDrop'

/**
 * AccountMenu is the sidebar's account row (design-system.html, Sidebar and usage): avatar, name,
 * email, one button that opens the menu: Your profile, Connections (an amber count when a connection
 * needs you), Admin, What can I drop?, Theme as Light, Dark and System inline, then Sign out. An amber
 * dot sits on the avatar while a connection needs you, and the row is lifted on the pages it leads to.
 *
 * Sign out is a plain form post: the server clears both cookies and answers with a 303 the browser
 * follows to the identity provider's logout page. A fetch could not follow that redirect. onSelect is
 * prevented so the menu stays open until the navigation starts: closing it unmounts this portal,
 * form included, and a submit button whose form has left the document submits nothing. It is hidden
 * when the instance has no sign-in, because there is nothing to sign out of. Just before the post it
 * notes the sign-out in this tab, so the sign-in screen it ends on says so (lib/arrival.ts).
 */
const themes = [
  { value: 'light', label: 'Light', Icon: Sun },
  { value: 'dark', label: 'Dark', Icon: Moon },
  { value: 'system', label: 'System', Icon: Monitor },
] as const satisfies readonly { value: Theme; label: string; Icon: typeof Sun }[]

export default function AccountMenu({ me, instance, collapsed }: { me: User; instance: Instance; collapsed: boolean }) {
  const [limits, setLimits] = useState(false)
  const { theme, setTheme } = useTheme()
  const { pathname } = useLocation()
  const connections = useConnections()
  const needs = connections.data?.filter((c) => c.state === 'needs_reauth').length ?? 0
  const canSignOut = instance.authProvider !== 'none'
  const own = `/users/${encodeURIComponent(me.id)}`
  // The account row takes the selected look on the pages it leads to: Connections, Admin, your profile.
  const current = pathname.startsWith('/connections') || pathname.startsWith('/admin/') || pathname === own
  const trigger = (
    <Menu.Trigger
      aria-label={needs ? `Account menu, ${needs} connection needs you` : 'Account menu'}
      className={cn(
        'flex w-full items-center gap-2.5 overflow-hidden rounded-md p-1.5 text-left whitespace-nowrap outline-none transition-colors duration-[120ms] hover:bg-hover focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-focus data-[state=open]:bg-hover',
        current && 'bg-[var(--lift-bg)] shadow-lift',
      )}
    >
      <span className="relative grid shrink-0">
        <Avatar name={me.name} email={me.email} src={me.avatarUrl ?? me.picture} size={28} />
        {needs > 0 && <span aria-hidden="true" className="absolute -top-px -right-px size-[9px] rounded-full bg-warning shadow-[0_0_0_2px_var(--canvas)]" />}
      </span>
      <span className={cn('grid min-w-0 flex-1', collapsed && 'sr-only')}>
        <span className="truncate text-label font-medium">{me.name || me.email}</span>
        <span className="truncate text-xs text-text-muted">{me.email}</span>
      </span>
      {!collapsed && <ChevronsUpDown aria-hidden="true" className="ml-auto size-4 shrink-0 text-faint" />}
    </Menu.Trigger>
  )
  const go = (to: string) => (pathname === to || (to === '/connections' && pathname === '/connections/tokens') || (to === '/admin/users' && pathname.startsWith('/admin/')) ? 'bg-hover [&_svg]:text-accent-text!' : undefined)
  return (
    <>
      <Menu.Root>
        {collapsed ? <Tooltip label={`${me.name || me.email} · account`} side="right">{trigger}</Tooltip> : trigger}
        <Menu.Content side={collapsed ? 'right' : 'top'} align="end" className="w-[216px] min-w-0">
          <div className="flex items-center gap-2.5 px-2 pt-2 pb-2.5">
            <Avatar name={me.name} email={me.email} src={me.avatarUrl ?? me.picture} size={28} />
            <div className="grid min-w-0">
              <b className="truncate text-label font-semibold">{me.name || me.email}</b>
              <span className="truncate text-xs text-text-muted">{me.email}</span>
            </div>
          </div>
          <Menu.Item asChild className={go(own)}>
            <Link to={own}>
              <UserIcon aria-hidden="true" />
              Your profile
            </Link>
          </Menu.Item>
          <Menu.Item asChild className={go('/connections')}>
            <Link to="/connections">
              <Plug aria-hidden="true" />
              Connections
              {needs > 0 && (
                <span title={`${needs} connection needs you to sign in again`} className="ml-auto inline-flex items-center gap-[5px] text-xs font-medium text-warning before:size-1.5 before:rounded-full before:bg-current before:content-['']">
                  {needs}
                </span>
              )}
            </Link>
          </Menu.Item>
          {me.admin && (
            <Menu.Item asChild className={go('/admin/users')}>
              <Link to="/admin/users">
                <Shield aria-hidden="true" />
                Admin
              </Link>
            </Menu.Item>
          )}
          <Menu.Item onSelect={() => setLimits(true)}>
            <Info aria-hidden="true" />
            What can I drop?
          </Menu.Item>
          <Menu.Separator />
          {/* Theme is a row with the three choices inline, as the system's segmented control. */}
          <div className="flex h-10 items-center gap-2.5 pr-1 pl-2 text-label [&>svg]:size-[15px] [&>svg]:text-text-muted">
            <SunMoon aria-hidden="true" />
            <span id="theme-label">Theme</span>
            <Menu.RadioGroup aria-labelledby="theme-label" value={theme} onValueChange={(v) => setTheme(v as Theme)} className={cn(segTrack, 'ml-auto h-7')}>
              {themes.map(({ value, label, Icon }) => (
                <DM.RadioItem
                  key={value}
                  value={value}
                  aria-label={label}
                  onSelect={(e) => e.preventDefault()}
                  className={cn(segItem, 'px-[7px] data-[highlighted]:text-text')}
                >
                  <Icon aria-hidden="true" />
                </DM.RadioItem>
              ))}
            </Menu.RadioGroup>
          </div>
          {canSignOut && (
            <>
              <Menu.Separator />
              <form method="post" action="/auth/logout" onSubmit={noteSignOut}>
                <Menu.Item asChild onSelect={(event) => event.preventDefault()}>
                  <button type="submit" className="w-full">
                    <LogOut aria-hidden="true" />
                    Sign out
                  </button>
                </Menu.Item>
              </form>
            </>
          )}
        </Menu.Content>
      </Menu.Root>
      <WhatCanIDrop open={limits} onOpenChange={setLimits} instance={instance} />
    </>
  )
}
