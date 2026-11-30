import { FolderUp, Plug, Plus, Zap } from 'lucide-react'
import { useId, type ReactNode } from 'react'
import { Link } from 'react-router'
import { useOpenConnect } from '../components/connect/openConnect'
import { fastest } from '../components/connect/parts'
import Button from '../components/ui/Button'
import { buttonClass } from '../components/ui/buttonClass'
import { cn } from '../components/ui/cn'

/**
 * Way is one card of the first-drop state: a tile and a title, one sentence, and its action at the
 * bottom right, with any words before the action on the left of the same line.
 */
function Way({ icon, ai = false, title, mark, text, drop = false, children }: { icon: ReactNode; ai?: boolean; title: string; mark?: ReactNode; text: string; drop?: boolean; children: ReactNode }) {
  const id = useId()
  return (
    <section
      aria-labelledby={id}
      className={cn(
        'flex min-w-0 flex-col gap-3 rounded-card p-5',
        drop ? 'border-[1.5px] border-dashed border-line-strong' : 'bg-surface shadow-[inset_0_0_0_1px_var(--line),var(--e1)]',
      )}
    >
      <div className="flex items-center gap-2.5">
        <span aria-hidden="true" className={cn('grid size-9 shrink-0 place-items-center rounded-md [&_svg]:size-[18px]', ai ? 'bg-ai-soft text-ai' : 'bg-accent-soft text-accent-text')}>
          {icon}
        </span>
        <h3 id={id} className="text-base font-semibold tracking-[-.008em]">
          {title}
        </h3>
        {mark}
      </div>
      <p className="text-label text-text-muted">{text}</p>
      {children}
    </section>
  )
}

const act = 'mt-auto flex flex-wrap items-center justify-end gap-2.5 text-label [&>span]:flex-[1_1_auto]'

/**
 * DropHero stands in for the bar until the reader has a drop (design-system.html, Empty states): the
 * one place that explains at length, as two ways in side by side. Asking an agent comes first, marked
 * Fastest, and its Connect agent opens Connect your agent, where the instructions are; none of them
 * are on this page. Dropping a folder keeps the dashed edge of a drop target, and its New drop is the
 * sidebar's own. The whole page still takes a folder dragged onto it. On a phone the two stack and
 * there is no folder to drop, so the folder's card says to open the page on a computer and offers a
 * zip.
 */
export default function DropHero({ onNewDrop, onChooseZip }: { onNewDrop: () => void; onChooseZip: () => void }) {
  const titleId = useId()
  const openConnect = useOpenConnect()
  // Outside the app shell there is no dialog to open here; the address opens it over Home.
  const connect = openConnect ? (
    <button type="button" onClick={openConnect} aria-haspopup="dialog" className={buttonClass({ variant: 'ai' })}>
      <Plug aria-hidden="true" />
      Connect agent
    </button>
  ) : (
    <Link to="/connect" className={cn(buttonClass({ variant: 'ai' }), 'no-underline')}>
      <Plug aria-hidden="true" />
      Connect agent
    </Link>
  )
  return (
    <section aria-labelledby={titleId} className="mx-auto grid w-full max-w-[880px] gap-5 pt-4 pb-8">
      <h2 id={titleId} className="text-center text-xl font-semibold tracking-[-0.015em]">
        Put your first drop online
      </h2>
      <div className="grid gap-4 md:grid-cols-2">
        <Way
          icon={<Plug />}
          ai
          title="Ask your agent"
          mark={
            <span className={fastest}>
              <Zap aria-hidden="true" />
              Fastest
            </span>
          }
          text="Claude Code, Codex or any agent with a terminal builds the page and puts it online for you."
        >
          <div className={act}>{connect}</div>
        </Way>
        <Way icon={<FolderUp />} title="Drop a folder" text="Any folder with an index.html at the top. Usually the one your tool builds: dist, build or out." drop>
          <div className={cn(act, 'max-sm:hidden')}>
            <span>Drag it anywhere on this page, or</span>
            <Button onClick={onNewDrop}>
              <Plus aria-hidden="true" />
              New drop
            </Button>
          </div>
          <div className={cn(act, 'sm:hidden')}>
            <span className="text-text-muted">To drop a folder, open this page on a computer.</span>
            <Button onClick={onChooseZip}>
              <Plus aria-hidden="true" />
              Choose a zip
            </Button>
          </div>
        </Way>
      </div>
    </section>
  )
}
