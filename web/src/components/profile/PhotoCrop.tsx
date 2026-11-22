import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent as ReactPointerEvent } from 'react'
import { clampCrop, cropToFile, initialCrop, minDiameter, moveCrop, resizeCrop, type Crop } from '../../lib/crop'
import Button from '../ui/Button'
import Dialog from '../ui/Dialog'

type Drag = { kind: 'move' | 'size'; startX: number; startY: number; scale: number; from: Crop }

/**
 * PhotoCrop is the step between choosing a file and uploading it (design/components/profile.md,
 * Photo): the title, the image, a dashed circle over the part that becomes the photo, and Save. No
 * sentence explains it: the circle and its handle say what to do. The
 * circle moves by dragging it, and grows or shrinks by dragging its handle or with the Size slider;
 * the image outside it is dimmed. From the keyboard, the arrow keys move the focused circle (Shift
 * for bigger steps) and + and - change its size, and the slider does the same.
 *
 * The crop is kept in the image's own pixels and drawn in percentages, so the picture on screen can
 * be any size without measuring it except while dragging. Save draws the circle's square on a canvas
 * (at most 512px a side) and hands that file to onSave; the circle itself is the avatar's own
 * rounding, so the square is what is stored.
 */
export default function PhotoCrop({
  file,
  maxBytes,
  pending,
  error,
  onSave,
  onCancel,
}: {
  file: File
  maxBytes: number
  pending: boolean
  error: string | null
  onSave: (f: File) => void
  onCancel: () => void
}) {
  const [url] = useState(() => URL.createObjectURL(file))
  const [size, setSize] = useState<{ w: number; h: number } | null>(null)
  const [crop, setCrop] = useState<Crop | null>(null)
  const [failed, setFailed] = useState<string | null>(null)
  const img = useRef<HTMLImageElement>(null)
  const stage = useRef<HTMLDivElement>(null)
  const drag = useRef<Drag | null>(null)

  useEffect(() => () => URL.revokeObjectURL(url), [url])

  function loaded() {
    const el = img.current
    if (!el || !el.naturalWidth) return
    const s = { w: el.naturalWidth, h: el.naturalHeight }
    setSize(s)
    setCrop(initialCrop(s.w, s.h))
  }

  function begin(kind: Drag['kind'], e: ReactPointerEvent<HTMLElement>) {
    if (!crop || !size || !stage.current) return
    e.preventDefault()
    e.stopPropagation()
    e.currentTarget.setPointerCapture?.(e.pointerId)
    const box = stage.current.getBoundingClientRect()
    drag.current = { kind, startX: e.clientX, startY: e.clientY, scale: size.w / (box.width || size.w), from: crop }
  }

  function follow(e: ReactPointerEvent<HTMLElement>) {
    const g = drag.current
    if (!g || !size) return
    const dx = (e.clientX - g.startX) * g.scale
    const dy = (e.clientY - g.startY) * g.scale
    if (g.kind === 'move') setCrop(moveCrop(g.from, dx, dy, size.w, size.h))
    // The handle sits on the circle's lower right; dragging it outward (right or down) grows the
    // circle around the same centre, and inward shrinks it.
    else setCrop(resizeCrop(g.from, g.from.d + (dx + dy), size.w, size.h))
  }

  function end() {
    drag.current = null
  }

  function onKey(e: KeyboardEvent<HTMLButtonElement>) {
    if (!crop || !size) return
    const step = (e.shiftKey ? 0.1 : 0.02) * Math.min(size.w, size.h)
    const moves: Record<string, [number, number]> = { ArrowLeft: [-step, 0], ArrowRight: [step, 0], ArrowUp: [0, -step], ArrowDown: [0, step] }
    if (moves[e.key]) {
      e.preventDefault()
      setCrop(moveCrop(crop, moves[e.key][0], moves[e.key][1], size.w, size.h))
    } else if (e.key === '+' || e.key === '=' || e.key === '-' || e.key === '_') {
      e.preventDefault()
      setCrop(resizeCrop(crop, crop.d + (e.key === '+' || e.key === '=' ? step : -step), size.w, size.h))
    }
  }

  async function save() {
    if (!crop || !img.current) return
    setFailed(null)
    try {
      onSave(await cropToFile(img.current, crop, file.type, maxBytes))
    } catch (err) {
      setFailed((err as Error).message)
    }
  }

  const pct = (n: number, of: number) => `${Math.round((n / of) * 1e6) / 1e4}%`
  const min = size ? minDiameter(size.w, size.h) : 0
  const max = size ? Math.min(size.w, size.h) : 0
  const problem = failed ?? error

  return (
    <Dialog
      open
      onOpenChange={(o) => {
        if (!o && !pending) onCancel()
      }}
      title="Crop your photo"
      footer={
        <>
          <Button variant="secondary" onClick={onCancel} disabled={pending}>
            Cancel
          </Button>
          <Button onClick={() => void save()} disabled={!crop} loading={pending}>
            Save
          </Button>
        </>
      }
    >
      <div className="grid gap-4">
        <div className="grid place-items-center rounded-card bg-sunken p-3">
          {/* The stage is exactly the picture's box, so the circle's percentages are of the image. */}
          <div ref={stage} className="relative inline-block max-w-full touch-none overflow-hidden rounded-md select-none">
            <img
              ref={img}
              src={url}
              alt={`The file you chose, ${file.name}`}
              onLoad={loaded}
              onError={() => setFailed('This file could not be read as an image.')}
              draggable={false}
              className="block max-h-[min(60vh,420px)] max-w-full"
            />
            {crop && size && (
              // A button, so it takes the focus and the keys; it has no click of its own.
              <button
                type="button"
                aria-label="Photo area. Arrow keys move it, plus and minus change its size."
                onKeyDown={onKey}
                onPointerDown={(e) => begin('move', e)}
                onPointerMove={follow}
                onPointerUp={end}
                onPointerCancel={end}
                style={{ left: pct(crop.x, size.w), top: pct(crop.y, size.h), width: pct(crop.d, size.w), height: pct(crop.d, size.h) }}
                // The huge shadow dims everything outside the circle; the stage clips it to the image.
                className="absolute cursor-move rounded-full border-2 border-dashed border-white shadow-[0_0_0_9999px_rgba(15,23,42,.55)] outline-none focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus"
              >
                <span
                  aria-hidden="true"
                  onPointerDown={(e) => begin('size', e)}
                  onPointerMove={follow}
                  onPointerUp={end}
                  onPointerCancel={end}
                  // On the circle's edge at its lower right, 45 degrees from the centre.
                  className="absolute top-[85.36%] left-[85.36%] size-4 -translate-x-1/2 -translate-y-1/2 cursor-nwse-resize rounded-full border-2 border-white bg-accent shadow-e1 [@media(pointer:coarse)]:size-6"
                />
              </button>
            )}
          </div>
        </div>
        {crop && size && (
          <label className="flex items-center gap-3 text-label">
            <span className="text-text-muted">Size</span>
            <input
              type="range"
              min={Math.floor(min)}
              max={Math.floor(max)}
              value={Math.round(crop.d)}
              onChange={(e) => setCrop(clampCrop(resizeCrop(crop, Number(e.target.value), size.w, size.h), size.w, size.h))}
              className="min-w-0 flex-1 accent-[var(--accent)]"
            />
          </label>
        )}
        {problem && (
          <p role="alert" className="text-label text-danger">
            {problem}
          </p>
        )}
      </div>
    </Dialog>
  )
}
