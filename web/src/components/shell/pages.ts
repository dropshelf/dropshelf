import { Bookmark, Hourglass, House, Share2, User, type LucideIcon } from 'lucide-react'

export type PageKey = 'home' | 'yours' | 'expiring' | 'shared' | 'bookmarks'

/**
 * PAGES is the Browse section of the sidebar and the five dashboard pages, in their order. Home is
 * the root: every drop the reader may see, their own among them, read from the listing with
 * all=true (an admin sees every drop there). The DropShelf mark opens it too.
 */
export const PAGES: Record<PageKey, { path: string; title: string; icon: LucideIcon; subtitle?: string }> = {
  home: { path: '/', title: 'Home', icon: House, subtitle: 'Every drop you can see: yours, and the ones colleagues have made visible to you.' },
  yours: { path: '/yours', title: 'Your drops', icon: User },
  expiring: { path: '/expiring', title: 'Expiring soon', icon: Hourglass, subtitle: 'Your drops that go offline within a week, soonest first. Extend one from its time badge or settings.' },
  shared: { path: '/shared', title: 'Shared with me', icon: Share2, subtitle: 'Drops colleagues have shared with you. Only the people they invited can see them.' },
  bookmarks: { path: '/bookmarks', title: 'Bookmarks', icon: Bookmark, subtitle: 'Only you can see what you have bookmarked, your own drops included.' },
}

export const PAGE_KEYS: PageKey[] = ['home', 'yours', 'expiring', 'shared', 'bookmarks']
