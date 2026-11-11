import type { Drop, Instance, User, Version } from '../../api/types'
import type { BoxPin, ThreadPins } from '../drop/Comments'
import type { OpenWhere } from '../drops/state'
import * as Tabs from '../ui/Tabs'
import NeedsYou from './NeedsYou'
import Overview from './Overview'
import Settings from './Settings'

export type Tab = 'overview' | 'settings'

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
      {mine && <NeedsYou drop={drop} instance={instance} versions={versions} onPreview={onPreview} onOtherLengths={() => onGo('keep')} />}
      <Tabs.Root value={edit ? tab : 'overview'} onValueChange={(v) => onTab(v as Tab)} className="flex min-h-0 flex-1 flex-col">
        <Tabs.List aria-label="Panel">
          <Tabs.Trigger value="overview">Overview</Tabs.Trigger>
          {edit && <Tabs.Trigger value="settings">Settings</Tabs.Trigger>}
        </Tabs.List>
        <Tabs.Content value="overview" className="relative min-h-0 flex-1 overflow-y-auto outline-none">
          <Overview drop={drop} me={me} focusBox={where === 'comments' && !comment} highlight={comment} highlightKey={commentKey} edit={edit} onGo={onGo} boxPin={boxPin} pins={pins} />
        </Tabs.Content>
        {edit && (
          <Tabs.Content value="settings" className="relative min-h-0 flex-1 overflow-y-auto outline-none">
            <Settings drop={drop} me={me} instance={instance} versions={versions} onPreview={onPreview} onDeleted={onDeleted} onRenamed={onRenamed} versionsAsked={where === 'versions'} />
          </Tabs.Content>
        )}
      </Tabs.Root>
    </aside>
  )
}
