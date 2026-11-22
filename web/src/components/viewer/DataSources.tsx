import { DatabaseZap } from 'lucide-react'
import { useLocation } from 'react-router'
import { useDropAccess } from '../../api/connections'
import { useInstance } from '../../api/queries'
import { slotComponents } from '../../lib/extend'
import { DotWord } from '../connectors/bits'
import { Slot } from '../Slot'
import * as Menu from '../ui/Menu'
import Tooltip from '../ui/Tooltip'

/**
 * DataSources is the toolbar's Data item: the drop loads its data with the access of whoever looks
 * at it, so this lists each server its calls sign the member in to, with whether they are connected.
 * Connect opens the Connections page for that server, which comes back here. Whatever is registered
 * for the slot viewer.data.access takes the place of the line about whose access loads the drop.
 *
 * It is drawn only for a drop that has such calls (the read answers 404 otherwise).
 */
export default function DataSources({ slug, toolClass, onChanged }: { slug: string; toolClass: string; onChanged: () => void }) {
  const access = useDropAccess(slug)
  const { pathname, search } = useLocation()
  const replaced = slotComponents('viewer.data.access', useInstance().data?.features).length > 0
  if (!access.data) return null
  const back = `${pathname}${search}`
  return (
    <Menu.Root>
      <Tooltip label="Data">
        <Menu.Trigger asChild>
          <button type="button" aria-label="Data" className={toolClass}>
            <DatabaseZap aria-hidden="true" />
          </button>
        </Menu.Trigger>
      </Tooltip>
      <Menu.Content side="top" align="center" className="w-72">
        <Menu.Label>Data</Menu.Label>
        {replaced ? (
          <Slot name="viewer.data.access" slug={slug} onChanged={onChanged} />
        ) : (
          <Menu.Label className="font-normal text-text-muted">This drop loads its data with your own access.</Menu.Label>
        )}
        <Menu.Separator />
        <Menu.Group aria-label="Servers this drop calls">
          {access.data.sources.map((s) =>
            s.connected ? (
              <Menu.Item key={s.name} aria-label={`${s.name}, Connected`} onSelect={(e) => e.preventDefault()} className="justify-between">
                <span className="truncate font-mono">{s.name}</span>
                <DotWord tone="success">Connected</DotWord>
              </Menu.Item>
            ) : (
              <Menu.Item key={s.name} asChild className="justify-between">
                <a href={`/connections?connect=${encodeURIComponent(s.name)}&returnTo=${encodeURIComponent(back)}`} aria-label={`${s.name}, Connect`}>
                  <span className="truncate font-mono">{s.name}</span>
                  <span className="font-semibold text-accent-text underline underline-offset-3">Connect</span>
                </a>
              </Menu.Item>
            ),
          )}
        </Menu.Group>
      </Menu.Content>
    </Menu.Root>
  )
}
