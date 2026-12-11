import { useEffect, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode, type RefObject } from 'react'
import { holdAtEdge, jumped, place, type Box, type Side } from './place'
import type { Tracked } from './usePinBridge'

/** How long Send waits after its container jumped. */
const SETTLE = 300

type Measured = { frame: Box; stage: Box; size: { width: number; height: number } }

const sameBox = (a: Box, b: Box) => a.left === b.left && a.top === b.top && a.width === b.width && a.height === b.height

/**
 * PinLayer is the layer over the frame that the box at a spot and the card at a pin are drawn on. It
 * measures the frame and the stage, places its child from the tracked rectangle, and renders nothing
 * while there is no rectangle to place from.
 *
 * The rectangle is the pin's, in the frame's own viewport, as the pin script reported it. The layer
 * adds where the frame is in the stage, measured again when either changes size and when anything
 * scrolls, so a stage that scrolls takes the child along. The child measures itself, and is placed
 * with the size it has. settling is true for 300 ms after the child appears, and after it has moved
 * more than 24px from where it last rested, in one jump or in many small steps, for as long as it
 * keeps moving: what it holds keeps its Send from taking a press meant for what was there before.
 * The page says where the pin is, so the page cannot be what decides that a move was small.
 *
 * The layer lets presses through to the page; only the child takes them. It says the stage's height
 * as --stage-h, for the child to limit its own by.
 */
/** The toolbar's band at the bottom of the stage: 28px under it, its 44px, and 8px of air. */
const TOOLBAR = 80

export default function PinLayer({ frame, tracked, holdOutOfView, children }: {
  frame: RefObject<HTMLIFrameElement | null>
  tracked: Tracked | null
  /** Keep the child at the frame's edge when its pin is out of view; otherwise render nothing then. */
  holdOutOfView: boolean
  children: (at: { side: Side; settling: boolean }) => ReactNode
}): ReactNode {
  const root = useRef<HTMLDivElement>(null)
  const box = useRef<HTMLDivElement>(null)
  const [measured, setMeasured] = useState<Measured | null>(null)
  const [settling, setSettling] = useState(false)
  // Where the child last rested, and where it is now.
  const rest = useRef<{ left: number; top: number } | null>(null)
  const now = useRef<{ left: number; top: number } | null>(null)
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)

  const rect = tracked?.rect ?? null
  const shown = rect !== null && (tracked!.inView || holdOutOfView)
  // What was measured belongs to the last showing: the next one measures before it is seen.
  if (!shown && measured) setMeasured(null)

  // Measured before the first paint, so the child is never seen at the wrong place, and again when
  // the frame, the stage or the child changes size, and when anything scrolls or the window resizes.
  useLayoutEffect(() => {
    if (!shown) return
    const measure = () => {
      const r = root.current?.getBoundingClientRect()
      const f = frame.current?.getBoundingClientRect()
      const b = box.current?.getBoundingClientRect()
      if (!r || !f || !b) return
      const next: Measured = {
        // The stage less the band at its bottom where the toolbar floats above the layer.
        stage: { left: 0, top: 0, width: r.width, height: Math.max(0, r.height - TOOLBAR) },
        frame: { left: f.left - r.left, top: f.top - r.top, width: f.width, height: f.height },
        size: { width: b.width, height: b.height },
      }
      setMeasured((was) => (was && sameBox(was.stage, next.stage) && sameBox(was.frame, next.frame) && was.size.width === next.size.width && was.size.height === next.size.height ? was : next))
    }
    measure()
    const observer = typeof ResizeObserver === 'undefined' ? null : new ResizeObserver(measure)
    for (const el of [root.current, frame.current, box.current]) if (el) observer?.observe(el)
    // Scroll does not bubble, so it is caught on the way down: the stage's scroll is one of them.
    window.addEventListener('scroll', measure, true)
    window.addEventListener('resize', measure)
    return () => {
      observer?.disconnect()
      window.removeEventListener('scroll', measure, true)
      window.removeEventListener('resize', measure)
    }
  }, [shown, frame])

  const at = shown && measured ? place(tracked!.inView ? rect : holdAtEdge(rect, measured.frame), measured.frame, measured.stage, measured.size) : null
  const left = at?.left
  const top = at?.top
  useLayoutEffect(() => {
    if (left === undefined || top === undefined) {
      rest.current = null
      now.current = null
      return
    }
    now.current = { left, top }
    // Appearing counts as a move, and so does any move while it has not come to rest.
    const waiting = timer.current !== undefined
    if (rest.current !== null && !waiting && !jumped(rest.current, now.current)) return
    setSettling(true)
    clearTimeout(timer.current)
    timer.current = setTimeout(() => {
      timer.current = undefined
      rest.current = now.current
      setSettling(false)
    }, SETTLE)
  }, [left, top])
  useEffect(() => () => clearTimeout(timer.current), [])

  if (!shown) return null
  return (
    <div ref={root} data-pin-layer="" className="absolute inset-0" style={{ '--stage-h': measured ? `${measured.stage.height + TOOLBAR}px` : undefined } as CSSProperties}>
      <div
        ref={box}
        data-side={at?.side ?? 'below-right'}
        // Its own width wherever it is: an absolute box near the right edge would otherwise shrink to fit.
        className="pointer-events-auto absolute w-max"
        // Until it is measured it is laid out, to be measured, and not seen. Not hidden: what it holds
        // may take the focus as it mounts, and a hidden element cannot.
        style={at ? { left: at.left, top: at.top } : { left: 0, top: 0, opacity: 0, pointerEvents: 'none' }}
      >
        {children({ side: at?.side ?? 'below-right', settling })}
      </div>
    </div>
  )
}
