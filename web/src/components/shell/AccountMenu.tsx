import { Info, Key, LogOut, Monitor, Moon, MoreVertical, Shield, Sun, User as UserIcon } from 'lucide-react'
import { useState } from 'react'
import { Link } from 'react-router'
import type { Instance, User } from '../../api/types'
import { useTheme, type Theme } from '../../hooks/useTheme'
import { noteSignOut } from '../../lib/arrival'
import Avatar from '../ui/Avatar'
import { cn } from '../ui/cn'
import * as Menu from '../ui/Menu'
import Tooltip from '../ui/Tooltip'
import WhatCanIDrop from './WhatCanIDrop'

/**
 * AccountMenu is the sidebar's account row: avatar, name, email and the ⋮, one button that opens the
 * menu: Profile, Tokens, What can I drop?, Theme, a submenu with Light, Dark and System, a separator,
 * Sign out. There is no Help section; its items live here.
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
  const ThemeIcon = themes.find((t) => t.value === theme)?.Icon ?? Monitor
  const canSignOut = instance.authProvider !== 'none'
  const trigger = (
    <Menu.Trigger
      aria-label="Account menu"
      className={cn(
        'flex w-full items-center gap-3 text-left outline-none transition-colors duration-[120ms] hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:ring-inset data-[state=open]:bg-sidebar-accent',
        // Collapsed, the picture sits centred in a 40px tile as tall as the rail's rows, with corners
        // 4px rounder than the picture's so the two curves run parallel.
        collapsed ? 'h-10 justify-center rounded-card px-0' : 'h-12 rounded-sm px-2',
      )}
    >
      <Avatar name={me.name} email={me.email} src={me.avatarUrl ?? me.picture} size={32} className="rounded-md" />
      <span className={cn('grid min-w-0 flex-1 leading-tight', collapsed && 'sr-only')}>
        <span className="truncate text-sm font-semibold">{me.name || me.email}</span>
        <span className="truncate text-xs text-muted-foreground">{me.email}</span>
      </span>
      {!collapsed && <MoreVertical aria-hidden="true" className="ml-auto size-4 text-muted-foreground" />}
    </Menu.Trigger>
  )
  return (
    <>
      <Menu.Root>
        {collapsed ? <Tooltip label={me.name || me.email} side="right">{trigger}</Tooltip> : trigger}
        <Menu.Content side={collapsed ? 'right' : 'top'} align="end" className="min-w-56">
          <div className="mb-1 flex items-center gap-2 border-b px-2 pt-1 pb-2">
            <Avatar name={me.name} email={me.email} src={me.avatarUrl ?? me.picture} size={32} className="rounded-md" />
            <div className="grid min-w-0 leading-tight">
              <b className="truncate text-sm font-semibold">{me.name || me.email}</b>
              <span className="truncate text-xs text-muted-foreground">{me.email}</span>
            </div>
          </div>
          {/* Grouped by what each is about: you, then the instance (admins), then the app's preference and help, then Sign out alone. */}
          <Menu.Item asChild>
            <Link to={`/users/${encodeURIComponent(me.id)}`}>
              <UserIcon aria-hidden="true" className="size-4" />
              Profile
            </Link>
          </Menu.Item>
          <Menu.Item asChild>
            <Link to="/tokens">
              <Key aria-hidden="true" className="size-4" />
              Tokens
            </Link>
          </Menu.Item>
          {me.admin && (
            <>
              <Menu.Separator />
              <Menu.Item asChild>
                <Link to="/admin/users">
                  <Shield aria-hidden="true" className="size-4" />
                  Admin
                </Link>
              </Menu.Item>
            </>
          )}
          <Menu.Separator />
          <Menu.Sub>
            <Menu.SubTrigger>
              <ThemeIcon aria-hidden="true" className="size-4" />
              Theme
            </Menu.SubTrigger>
            <Menu.SubContent>
              <Menu.RadioGroup aria-label="Theme" value={theme} onValueChange={(v) => setTheme(v as Theme)}>
                {themes.map(({ value, label, Icon }) => (
                  <Menu.RadioItem key={value} value={value}>
                    <Icon aria-hidden="true" className="size-4" />
                    {label}
                  </Menu.RadioItem>
                ))}
              </Menu.RadioGroup>
            </Menu.SubContent>
          </Menu.Sub>
          <Menu.Item onSelect={() => setLimits(true)}>
            <Info aria-hidden="true" className="size-4" />
            What can I drop?
          </Menu.Item>
          {canSignOut && (
            <>
              <Menu.Separator />
              <form method="post" action="/auth/logout" onSubmit={noteSignOut}>
                <Menu.Item asChild onSelect={(event) => event.preventDefault()}>
                  <button type="submit" className="w-full">
                    <LogOut aria-hidden="true" className="size-4" />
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
