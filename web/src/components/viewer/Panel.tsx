import type { Drop, Instance, User, Version } from '../../api/types'
import Comments, { type BoxPin } from '../drop/Comments'
import type { Thread } from '../drop/useThread'
import type { CommentDraft } from '../drop/useCommentDraft'
import type { OpenWhere } from '../drops/state'
import * as Tabs from '../ui/Tabs'
import AgentHint from './AgentHint'
import Ident from './Ident'
import NeedsYou from './NeedsYou'
import Settings from './Settings'
import Versions from './Versions'
import type { Tab } from './tabs'

// A tab's body scrolls on its own beside the website; on a phone the whole sheet scrolls instead.
const body = 'relative outline-none min-[760px]:min-h-0 min-[760px]:flex-1 min-[760px]:overflow-y-auto'

/**
 * Panel is the viewer's right side (design-system.html, Viewer header and panel), 380px (320px
 * under 900px, a bottom sheet of 48% with a grab handle on phones): the needs-you callout on the
 * reader's own drops, the name, description, byline and reactions, then the tabs, Comments, Versions
 * and, on drops the reader can edit, Settings. Comments and Versions carry their counts.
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
  preview,
  onPreview,
  onDeleted,
  onRenamed,
  boxPin,
  thread,
  draft,
  ring,
  onHover,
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
  /** preview is the version the stage shows instead of the published one. */
  preview?: Version | null
  onPreview: (v: Version) => void
  onDeleted: () => void
  onRenamed: (slug: string) => void
  /** boxPin is the comment box's pin icon, given on a drop with a website. */
  boxPin?: BoxPin
  /** thread is the drop's comments and their pins, which the viewer holds so pins outlive the panel. */
  thread: Thread
  /** ring is the comment whose pin was clicked on the page: marked and brought into view, the focus left alone. */
  ring?: { id: string; key: number }
  /** onHover hears which comment in the thread is pointed at, for its pin on the page. */
  onHover?: (id: string, on: boolean) => void
  /** draft is the comment being written, which the viewer holds so the box on the page shares it. */
  draft: CommentDraft
}) {
  const mine = drop.owner.id === me.id
  const shown = tab === 'settings' && !edit ? 'comments' : tab
  const count = 'font-mono text-micro font-medium text-faint group-data-[state=active]/tab:text-text-muted'
  return (
    <aside
      aria-label="Details"
      className="flex h-[48%] shrink-0 flex-col overflow-y-auto rounded-t-card bg-surface shadow-[0_-1px_0_var(--line),var(--e3)] min-[760px]:h-auto min-[760px]:w-[320px] min-[760px]:overflow-visible min-[760px]:rounded-none min-[760px]:shadow-[inset_1px_0_0_var(--line)] min-[900px]:w-[380px]"
    >
      <div aria-hidden="true" className="mx-auto mt-2 h-1 w-9 shrink-0 rounded-full bg-line-strong min-[760px]:hidden" />
      {/* The draft callout goes to whoever uploaded the draft (the server names only the reader's own); the time callout to the owner. */}
      {(mine || drop.waitingVersion) && <NeedsYou drop={drop} owner={mine} instance={instance} versions={versions} onPreview={onPreview} onOtherLengths={() => onGo('keep')} />}
      <Ident drop={drop} me={me} edit={edit} onGo={onGo} />
      <Tabs.Root value={shown} onValueChange={(v) => onTab(v as Tab)} className="flex flex-col min-[760px]:min-h-0 min-[760px]:flex-1">
        <div className="shrink-0 px-4 pt-1 pb-3 shadow-[inset_0_-1px_0_var(--line)]">
          <Tabs.List aria-label="Panel">
            <Tabs.Trigger value="comments" className="group/tab">
              Comments{' '}
              <span className={count}>{drop.social.comments}</span>
            </Tabs.Trigger>
            <Tabs.Trigger value="versions" className="group/tab">
              Versions{' '}
              <span className={count}>{versions.length}</span>
            </Tabs.Trigger>
            {edit && <Tabs.Trigger value="settings">Settings</Tabs.Trigger>}
          </Tabs.List>
        </div>
        <Tabs.Content value="comments" className={body}>
          <div className="p-4">
            <Comments drop={drop} me={me} focusBox={where === 'comments' && !comment} highlight={comment} highlightKey={commentKey} aboveList={<AgentHint drop={drop} me={me} />} boxPin={boxPin} thread={thread} draft={draft} ring={ring} onHover={onHover} heading={false} />
          </div>
        </Tabs.Content>
        <Tabs.Content value="versions" className={body}>
          <Versions drop={drop} versions={versions} edit={edit} preview={preview ?? null} onPreview={onPreview} asked={where === 'versions'} />
        </Tabs.Content>
        {edit && (
          <Tabs.Content value="settings" className={body}>
            <Settings drop={drop} me={me} instance={instance} onDeleted={onDeleted} onRenamed={onRenamed} askDelete={where === 'delete'} />
          </Tabs.Content>
        )}
      </Tabs.Root>
    </aside>
  )
}
