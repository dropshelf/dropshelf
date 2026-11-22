import { FolderUp } from 'lucide-react'
import Button from '../components/ui/Button'

/**
 * DropHero stands in for the bar until the reader has a drop: the one place that explains at length.
 * On phones there is no folder to drop, so it says to open the page on a computer and offers a zip.
 */
export default function DropHero({ onChoose, onChooseZip }: { onChoose: () => void; onChooseZip: () => void }) {
  return (
    <div className="flex flex-col items-center gap-3 rounded-card border-[1.5px] border-dashed border-line-strong bg-surface px-6 py-14 text-center">
      <span aria-hidden="true" className="mb-1 grid size-12 place-items-center rounded-card bg-accent-soft text-accent-text">
        <FolderUp className="size-6" />
      </span>
      <h2 className="text-xl font-semibold tracking-[-0.015em]">Put your first website online</h2>
      <p className="max-w-md text-sm text-text-muted">Any folder with an index.html at the top. Usually the one your tool builds: dist, build or out.</p>
      <p className="mt-1 hidden items-center gap-2 text-label sm:flex">
        Drag it anywhere on this page, or
        <Button onClick={onChoose}>Choose folder</Button>
      </p>
      <div className="flex flex-col items-center gap-2 sm:hidden">
        <p className="text-label text-text-muted">To drop a folder, open this page on your computer.</p>
        <Button onClick={onChooseZip}>Choose a zip</Button>
      </div>
    </div>
  )
}
