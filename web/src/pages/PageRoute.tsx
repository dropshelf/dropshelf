import { useLocation, useParams } from 'react-router'
import { PAGES, PAGE_KEYS, type PageKey } from '../components/shell/pages'
import Dashboard from './Dashboard'

/**
 * PageRoute is the one element every dashboard address renders: the five pages by their path, and
 * /drops/:slug as the viewer over the page the reader came from (the card put it in the location
 * state), or over Home on a direct load. One element type for all of them, so React keeps the
 * page mounted when the viewer opens: what was searched stays searched, the arrows walk the order on
 * screen, and closing gives the focus back to the card.
 */
export default function PageRoute() {
  const { slug } = useParams()
  const location = useLocation()
  const from = (location.state as { page?: PageKey } | null)?.page
  const byPath = PAGE_KEYS.find((k) => PAGES[k].path === location.pathname)
  const page: PageKey = slug ? (from && from in PAGES ? from : 'home') : (byPath ?? 'home')
  return <Dashboard page={page} viewerSlug={slug ? decodeURIComponent(slug) : undefined} />
}
