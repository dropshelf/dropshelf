import { createContext, useContext } from 'react'

export type SidebarState = {
  /** open is the desktop sidebar expanded; collapsed is the icon rail. Remembered as od.sidebar. */
  open: boolean
  toggle: () => void
  /** mobileOpen is the sheet under 768px. */
  mobileOpen: boolean
  setMobileOpen: (o: boolean) => void
}

export const SidebarContext = createContext<SidebarState | null>(null)

/** useSidebar reads the sidebar's state. Outside a provider it is open and inert, for leaf tests. */
export function useSidebar(): SidebarState {
  return useContext(SidebarContext) ?? { open: true, toggle: () => {}, mobileOpen: false, setMobileOpen: () => {} }
}
