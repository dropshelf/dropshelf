import { useId, useRef, useState, type DragEvent } from 'react'
import { collectFromDataTransfer, collectFromFileList, type Collection } from '../lib/collect'

type Props = { onCollect: (c: Collection) => void; disabled?: boolean; label?: string }

// One constant each, because both strings are the button's visible words and its accessible name.
const reading = 'Reading files'
const hint = 'A build output folder with index.html at the top, or a zip of one.'

/**
 * carriesFiles asks whether a drag holds files at all, so that dragging selected text across the
 * page does not light the zone up or hand the form an empty collection. types is what a browser
 * exposes during dragover, where the files themselves are still protected; items is the fallback for
 * a drag data store that names no types.
 */
function carriesFiles(dt: DataTransfer | null): boolean {
  if (!dt) return false
  if (Array.from(dt.types ?? []).includes('Files')) return true
  return Array.from(dt.items ?? []).some((item) => item.kind === 'file')
}

/**
 * DropZone is a large labelled button (spec 11): drag a folder or a .zip onto it, or activate it to
 * open the folder picker. A second, smaller control picks files or a zip for browsers where the
 * folder picker is awkward. Collection happens in lib/collect; this component only wires events.
 */
export default function DropZone({ onCollect, disabled, label = 'Drag a folder or .zip here, or click to choose a folder' }: Props) {
  const hintId = useId()
  const folder = useRef<HTMLInputElement>(null)
  const files = useRef<HTMLInputElement>(null)
  const [dragging, setDragging] = useState(false)
  const [busy, setBusy] = useState(false)
  const [failed, setFailed] = useState<string | null>(null)
  // How many elements of this zone the drag is currently inside of. See onDragEnter.
  const depth = useRef(0)

  async function collect(p: Promise<Collection>) {
    setBusy(true)
    setFailed(null)
    let collected: Collection | null = null
    try {
      collected = await p
    } catch (err) {
      // A folder the browser will not read through to the end is the reachable failure: a file
      // removed mid-walk, a permission the picker did not really grant. Reporting it leaves the
      // reader something to try again, where an unhandled rejection would leave the zone stuck
      // saying it was reading files.
      setFailed(err instanceof Error ? err.message : String(err))
    } finally {
      setBusy(false)
    }
    if (collected) onCollect(collected)
  }

  function pick(input: HTMLInputElement) {
    // The selection is copied out before the input is cleared, because clearing it empties the
    // FileList this holds: nothing here may depend on when the collection gets around to reading it.
    const chosen = input.files ? Array.from(input.files) : []
    // Cleared so that choosing the same folder twice in a row still fires a change event.
    input.value = ''
    if (chosen.length > 0) void collect(collectFromFileList(chosen))
  }

  function onDragOver(e: DragEvent<HTMLButtonElement>) {
    // Always prevented: without it the browser takes a dropped file as a navigation and the page,
    // with whatever the reader had already filled in, is gone.
    e.preventDefault()
    if (!disabled && !dragging && carriesFiles(e.dataTransfer)) setDragging(true)
  }

  // dragenter and dragleave come in pairs, one pair per element the drag crosses, and a drag over the
  // zone's own text crosses into a child of it: the child's dragenter arrives first (bubbling to the
  // zone), then the zone's own dragleave, so counting the pairs is what tells a crossing apart from a
  // drag that really left. Chrome leaves relatedTarget null on dragleave, so the target itself cannot
  // answer that question.
  function onDragEnter(e: DragEvent<HTMLButtonElement>) {
    e.preventDefault()
    depth.current++
    // A zone that cannot take a drop right now does not offer to: only the default action is
    // prevented, so that a file dropped on it is never taken as a navigation away from the page.
    if (!disabled && carriesFiles(e.dataTransfer)) setDragging(true)
  }

  function onDragLeave() {
    depth.current = Math.max(0, depth.current - 1)
    if (depth.current === 0) setDragging(false)
  }

  function onDrop(e: DragEvent<HTMLButtonElement>) {
    e.preventDefault()
    depth.current = 0
    setDragging(false)
    if (disabled || !carriesFiles(e.dataTransfer)) return
    void collect(collectFromDataTransfer(e.dataTransfer))
  }

  return (
    <div className="space-y-2">
      <button
        type="button"
        disabled={disabled || busy}
        data-dragging={dragging}
        aria-busy={busy}
        // The name is on the control itself and is the same string as the words in it, so the two
        // cannot drift apart, and the sentence below the label is a description rather than part of
        // the name. Task 4 met the other half of this: a wrapping label names a form control but not
        // a button, and jsdom is happy either way.
        aria-label={busy ? reading : label}
        aria-describedby={hintId}
        onClick={() => folder.current?.click()}
        onDragEnter={onDragEnter}
        onDragOver={onDragOver}
        onDragLeave={onDragLeave}
        onDrop={onDrop}
        className="flex min-h-48 w-full flex-col items-center justify-center rounded-xl border-2 border-dashed border-gray-300 bg-white p-8 text-center text-muted transition data-[dragging=true]:border-brand data-[dragging=true]:bg-blue-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-brand"
      >
        {/* The zone's own text is not a drag target: with pointer events off, a drag across it never
            leaves the button at all, whatever the pair counting above concludes. */}
        <span className="pointer-events-none text-lg text-ink">{busy ? reading : label}</span>
        <span id={hintId} className="pointer-events-none mt-1 text-sm">{hint}</span>
      </button>
      <p className="text-sm text-muted">
        Or <button type="button" disabled={disabled || busy} className="text-brand underline" onClick={() => files.current?.click()}>choose files or a .zip</button>
      </p>
      {failed && (
        <p role="alert" className="rounded-md border border-red-200 bg-red-50 px-3 py-2 text-sm text-red">
          Those files could not be read: {failed}. Try again, or zip the folder and drop the zip.
        </p>
      )}
      <input ref={folder} data-testid="folder-input" type="file" className="hidden" {...{ webkitdirectory: '' }} multiple onChange={(e) => pick(e.target)} />
      <input ref={files} data-testid="file-input" type="file" className="hidden" multiple onChange={(e) => pick(e.target)} />
    </div>
  )
}
