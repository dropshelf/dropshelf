import type { Drop, Instance, User, Version } from '../../api/types'
import type { BoxPin, ThreadPins } from '../drop/Comments'
import type { OpenWhere } from '../drops/state'
import * as RTabs from '@radix-ui/react-tabs'
import NeedsYou from './NeedsYou'
import Overview from './Overview'
import Settings from './Settings'

export type Tab = 'overview' | 'settings'

// The tabs are tiles set apart from the header (design 1.32.0, the side panel ground exploration's
// "Tiles, spaced"): a 52px row, the height of the website's address bar beside it so the two rules
// line up, the open tab on a filled 8px tile, one rule under the row where the content starts.
// Words only, sized to their text, as navigation tabs are.
const tabClass =
  'inline-flex h-8 cursor-pointer items-center rounded-md px-2.5 text-sm font-semibold text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring data-[state=active]:bg-muted data-[state=active]:text-foreground'

/**
 * Panel is the viewer's right side, 380px (320px under 900px, a bottom sheet of 48% on phones): the
 * needs-you card on the reader's own drops, then the tabs, Overview and Settings on drops they can
 * edit. Activity is not built: the API has no history (a gap).
 */
export default function Panel({
  drop,
  me,
  instance,
  versions,
  edit,
  tab,
  onTab,
  where,
  comment,
  commentKey,
  onGo,
  onPreview,
  onDeleted,
  onRenamed,
  boxPin,
  pins,
}: {
  drop: Drop
  me: User
  instance: Instance
  versions: Version[]
  edit: boolean
  tab: Tab
  onTab: (t: Tab) => void
  where: OpenWhere
  /** comment is the comment a notification opened, highlighted in the thread. */
  comment?: string
  /** commentKey changes each time a door opens comment, the same one included. */
  commentKey?: string
  onGo: (w: OpenWhere) => void
  onPreview: (v: Version) => void
  onDeleted: () => void
  onRenamed: (slug: string) => void
  /** boxPin is the comment box's pin icon, given on a drop with a website. */
  boxPin?: BoxPin
  /** pins is the thread's way to the frame's pins, given while the viewer can show them. */
  pins?: ThreadPins
}) {
  const mine = drop.owner.id === me.id
  return (
    <aside aria-label="Details" className="flex h-[48%] shrink-0 flex-col border-t bg-card min-[760px]:h-auto min-[760px]:w-[320px] min-[760px]:border-t-0 min-[760px]:border-l min-[900px]:w-[380px]">
      <div aria-hidden="true" className="mx-auto mt-2 h-1 w-10 rounded-full bg-border min-[760px]:hidden" />
      {/* The draft card goes to whoever uploaded the draft (the server names only the reader's own); the time card to the owner. */}
      {(mine || drop.waitingVersion) && <NeedsYou drop={drop} owner={mine} instance={instance} versions={versions} onPreview={onPreview} onOtherLengths={() => onGo('keep')} />}
      <RTabs.Root value={edit ? tab : 'overview'} onValueChange={(v) => onTab(v as Tab)} className="flex min-h-0 flex-1 flex-col">
        <RTabs.List aria-label="Panel" className="flex h-13 shrink-0 items-center gap-1 border-b px-3">
          <RTabs.Trigger value="overview" className={tabClass}>
            Overview
          </RTabs.Trigger>
          {edit && (
            <RTabs.Trigger value="settings" className={tabClass}>
              Settings
            </RTabs.Trigger>
          )}
        </RTabs.List>
        <RTabs.Content value="overview" className="relative min-h-0 flex-1 overflow-y-auto outline-none">
          <Overview drop={drop} me={me} focusBox={where === 'comments' && !comment} highlight={comment} highlightKey={commentKey} edit={edit} onGo={onGo} boxPin={boxPin} pins={pins} />
        </RTabs.Content>
        {edit && (
          <RTabs.Content value="settings" className="relative min-h-0 flex-1 overflow-y-auto outline-none">
            <Settings drop={drop} me={me} instance={instance} versions={versions} onPreview={onPreview} onDeleted={onDeleted} onRenamed={onRenamed} versionsAsked={where === 'versions'} />
          </RTabs.Content>
        )}
      </RTabs.Root>
    </aside>
  )
}
