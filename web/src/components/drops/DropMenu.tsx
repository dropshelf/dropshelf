import { Copy, ExternalLink, MoreHorizontal, Settings } from 'lucide-react'
import type { Drop, User } from '../../api/types'
import { useToast } from '../../hooks/useToast'
import { canEdit } from '../../lib/roles'
import { cn } from '../ui/cn'
import * as Menu from '../ui/Menu'
import type { OpenWhere } from './state'

/**
 * DropMenu is a drop's secondary actions behind one "more" button, the card's at the picture's top
 * right and the list row's at its end (design-system.html, Drop card and Lists and tables): Copy
 * address, Open in new tab, and Settings for whoever may change it. The caller hides the button until
 * the card or row is hovered or focused; it stays while its menu is open.
 */
export default function DropMenu({ drop, me, onOpen, className }: { drop: Drop; me: User; onOpen: (where: OpenWhere) => void; className?: string }) {
  const toast = useToast()

  async function copy() {
    try {
      await navigator.clipboard.writeText(drop.url)
      toast.show('Address copied')
    } catch {
      toast.show('Copy did not work')
    }
  }

  return (
    <Menu.Root>
      <Menu.Trigger aria-label={`Actions for ${drop.slug}`} className={cn('grid cursor-pointer place-items-center rounded-md text-text-muted transition-colors duration-[120ms] hover:bg-hover hover:text-text focus-ring data-[state=open]:bg-press data-[state=open]:text-text [&_svg]:size-4', className)}>
        <MoreHorizontal aria-hidden="true" />
      </Menu.Trigger>
      <Menu.Content align="end">
        <Menu.Item onSelect={() => void copy()}>
          <Copy aria-hidden="true" />
          Copy address
        </Menu.Item>
        <Menu.Item asChild>
          <a href={drop.url} target="_blank" rel="noopener noreferrer">
            <ExternalLink aria-hidden="true" />
            Open in new tab
          </a>
        </Menu.Item>
        {canEdit(drop, me) && (
          <>
            <Menu.Separator />
            <Menu.Item onSelect={() => onOpen('settings')}>
              <Settings aria-hidden="true" />
              Settings
            </Menu.Item>
          </>
        )}
      </Menu.Content>
    </Menu.Root>
  )
}
