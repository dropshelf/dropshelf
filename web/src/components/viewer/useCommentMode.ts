import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react'
import type { Drop, Version } from '../../api/types'
import type { BoxPin } from '../drop/Comments'
import type { ThreadPins } from '../drop/useThread'
import { usePinBridge, type Picked } from './usePinBridge'

export type CommentMode = {
  /** Picking a spot on the website: the crosshair and the hint are on. */
  picking: boolean
  /** A spot can be picked now: the live version shows and the pin script has answered. */
  canPin: boolean
  /** Why a spot cannot be picked, once that is known; null while it can be, or the answer is still out. */
  why: string | null
  /** The thread's way to the frame's pins, while pins can be shown. */
  pins: ThreadPins | undefined
  /** The comment box's pin icon and attached spot, absent on a drop with no website. */
  boxPin: BoxPin | undefined
  /** For the stage: the frame's onLoad, and the page of the drop a pin chip moved it to. */
  onFrameLoad: () => void
  frameAt: { path: string; n: number } | undefined
  /** M's, from the dashboard: what a click on the pin icon does. */
  toggle: () => void
  /** Esc steps out one layer at a time: picking, then the attached spot. It reports whether it did. */
  escape: () => boolean
}

/**
 * useCommentMode is how a pinned comment is placed (design 2026-10-24 section 16): the pin icon in the
 * comment box picks a spot on the website, a pick ends picking and attaches the spot, and the comment
 * is written and posted in the comment box like any other. It owns the bridge to the pin script, the
 * two states (picking, a spot attached), and the pages a pin chip moves the frame to.
 *
 * Picking exists while the live version shows and the pin script has answered. Moving to another
 * drop or another page of it, a route change inside the page, previewing a version, a frame that
 * reloads or stops answering, all drop the spot; closing the viewer unmounts it.
 *
 * onClose is the viewer's close, for Esc pressed in the frame with nothing left to step out of;
 * onPinClicked opens the comment of a pin clicked on the website; onAttach opens the panel when a spot
 * is attached, so the comment box is there to write in.
 */
export function useCommentMode({ frame, drop, slug, preview, onClose, onPinClicked, onAttach }: {
  frame: RefObject<HTMLIFrameElement | null>
  drop: Drop | undefined
  slug: string
  preview: Version | null
  onClose: () => void
  onPinClicked: (id: string) => void
  onAttach: () => void
}): CommentMode {
  const [picking, setPicking] = useState(false)
  // The spot a pick attached, posted with the next comment.
  const [attached, setAttached] = useState<Picked | null>(null)
  // A page of the drop a pin chip moved the frame to.
  const [frameAt, setFrameAt] = useState<{ path: string; n: number } | null>(null)
  // Pages a chip moved the frame to that never answered: their pins' spots are gone.
  const [unreachable, setUnreachable] = useState<ReadonlySet<string>>(() => new Set())
  const dropSpot = () => {
    setPicking(false)
    setAttached(null)
  }

  // Another drop starts with nothing picked, on its front page.
  const [slugSeen, setSlugSeen] = useState(slug)
  if (slugSeen !== slug) {
    setSlugSeen(slug)
    dropSpot()
    setFrameAt(null)
    setUnreachable(new Set())
  }
  // Previewing a version ends picking, which exists only on the live version, and Back to published shows
  // the live front page rather than a page a pin chip moved the frame to.
  const [previewSeen, setPreviewSeen] = useState(preview)
  if (previewSeen !== preview) {
    setPreviewSeen(preview)
    if (preview) {
      dropSpot()
      setFrameAt(null)
    }
  }

  const framed = drop !== undefined && drop.currentDeploy !== null
  const bridge = usePinBridge(frame, drop?.url ?? '', framed && !preview)
  const canPin = bridge.available === true && !preview
  // A frame that stops answering (it went to another site, or a reload failed) drops picking and the
  // spot, so neither comes back by itself when the frame answers again.
  if (bridge.available === false && (picking || attached)) dropSpot()
  // A new live version may bring back a page that did not answer, so it is tried again.
  const liveDeploy = drop?.currentDeploy?.id ?? null
  const [liveSeen, setLiveSeen] = useState(liveDeploy)
  if (liveSeen !== liveDeploy) {
    setLiveSeen(liveDeploy)
    if (unreachable.size) setUnreachable(new Set())
  }
  // A page a chip moved the frame to that does not answer (a deploy removed it) is not left on screen:
  // the frame goes back to the front page and the pins made there say their spot is gone.
  if (frameAt && bridge.available === false && !preview) {
    setUnreachable(new Set(unreachable).add(frameAt.path))
    setFrameAt(null)
  }

  const { setMode, onPicked, onKey, onClicked, onNavigated, setPins, focus, path, located, onFrameLoad: bridgeLoad } = bridge
  // Whether picking is on as of the last render, for a pick that crosses an M or Esc on its way here.
  const pickingNow = useRef(false)
  useLayoutEffect(() => {
    pickingNow.current = picking && canPin
  }, [picking, canPin])

  // What the pin script is told: pick while picking, and drop the selection when nothing is picked or
  // attached. Once a spot is attached the script has stopped picking by itself and keeps it selected,
  // so nothing is sent.
  const tell = picking ? 'pick' : attached ? 'keep' : 'off'
  useEffect(() => {
    if (tell !== 'keep') setMode(tell === 'pick')
  }, [tell, setMode])

  const toggle = useCallback(() => {
    if (!canPin) return
    if (picking) setPicking(false)
    else {
      setAttached(null)
      setPicking(true)
    }
  }, [canPin, picking])
  const escape = useCallback(() => {
    if (picking) {
      setPicking(false)
      return true
    }
    if (attached) {
      setAttached(null)
      return true
    }
    return false
  }, [picking, attached])
  useEffect(() => {
    onPicked((p) => {
      // A pick sent before M or Esc stopped picking arrives after it: the page has already dropped its
      // selection, so it is not attached, and the page is told again that nothing is picked.
      if (!pickingNow.current) {
        setMode(false)
        return
      }
      setAttached(p)
      setPicking(false)
      onAttach()
    })
    onKey((k) => {
      if (k === 'm') toggle()
      else if (!escape()) onClose()
    })
    onClicked(onPinClicked)
    // A route change inside the page (a single-page site) shows another page without a load: the
    // spot belonged to the page that was showing, so it goes, as it does on a load.
    onNavigated(() => {
      setPicking(false)
      setAttached(null)
    })
    return () => {
      onPicked(null)
      onKey(null)
      onClicked(null)
      onNavigated(null)
    }
  }, [onPicked, onKey, onClicked, onNavigated, toggle, escape, onClose, onPinClicked, onAttach, setMode])

  // A reload or a move to another page starts over: whatever was selected is gone with the old page.
  const onFrameLoad = useCallback(() => {
    setPicking(false)
    setAttached(null)
    bridgeLoad()
  }, [bridgeLoad])

  const pins = useMemo<ThreadPins | undefined>(
    () =>
      canPin
        ? {
            path,
            located,
            setPins,
            focus,
            unreachable,
            moveTo: (to) => {
              setAttached(null)
              setPicking(false)
              setFrameAt((at) => ({ path: to, n: (at?.n ?? 0) + 1 }))
            },
          }
        : undefined,
    [canPin, path, located, setPins, focus, unreachable],
  )

  const why = canPin ? null : preview ? 'Pinning is available once published' : bridge.available === false ? "This drop can't take comments on the page" : null
  // The comment box's icon keeps its own name as its tooltip while the answer is still out.
  const unavailable = canPin ? null : (why ?? 'Pin to page')
  return {
    picking: picking && canPin,
    canPin,
    why,
    pins,
    boxPin: framed
      ? {
          state: picking && canPin ? 'picking' : attached ? 'attached' : 'off',
          unavailable,
          attachment: attached ? { anchor: attached.anchor, label: spotLabel(attached.anchor) } : null,
          onClick: toggle,
          onClear: () => setAttached(null),
          // Only the spot that was posted: one picked while the post was sending stays attached.
          onPosted: (posted) => setAttached((a) => (a && a.anchor === posted ? null : a)),
        }
      : undefined,
    onFrameLoad,
    frameAt: frameAt ?? undefined,
    toggle,
    escape,
  }
}

/** spotLabel names an attached spot for the chip: its text in quotes, or its tag when it has none. */
export function spotLabel(anchor: Picked['anchor']): string {
  const text = anchor.text.trim()
  if (!text) return anchor.tag
  // By characters, not UTF-16 units, so an emoji is never cut in half.
  const chars = Array.from(text)
  return `"${chars.length > 40 ? chars.slice(0, 39).join('') + '…' : text}"`
}
