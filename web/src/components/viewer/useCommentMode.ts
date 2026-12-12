import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react'
import type { Anchor, Drop, Version } from '../../api/types'
import type { BoxPin } from '../drop/Comments'
import type { ThreadPins } from '../drop/useThread'
import { usePinBridge, type Picked, type PinBridge, type Tracked } from './usePinBridge'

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
  /** The spot a pick attached, for the box beside it on the page. */
  spot: { anchor: Anchor; label: string } | null
  /** Drops the spot: the box's Cancel. */
  clearSpot: () => void
  /** A comment was posted with this spot; one picked since stays attached. */
  posted: (anchor: Anchor) => void
  /** The viewport is at least 760px wide, so the panel is beside the website and a box fits at the spot. */
  wide: boolean
  /** Where the tracked pin is in the frame, for what is drawn beside it. */
  tracked: Tracked | null
  /** For the card at a pin: the pin the pointer or the keyboard is on, a press on the page, and the focus handed back. */
  hovered: string | null
  /** Makes a pin stand out, or none: the comment pointed at in the thread. */
  highlight: (id: string | null) => void
  onPress: PinBridge['onPress']
  refocus: (id: string) => void
  /** Hears a pin clicked while the viewport is wide, where a click holds the pin's card open. */
  onCardClicked: PinBridge['onClicked']
  /** The comment whose card is open: its pin is the one the frame reports the place of. */
  setCard: (id: string | null) => void
  /** Counts the pages the frame has shown: a load or a route change in the page makes it one more. */
  page: number
}

const WIDE = '(min-width: 760px)'
const isWide = () => typeof window === 'undefined' || typeof window.matchMedia !== 'function' || window.matchMedia(WIDE).matches

/**
 * useCommentMode is how a pinned comment is placed (design 2026-10-24 section 16): the pin icon in the
 * comment box picks a spot on the website, a pick ends picking and attaches the spot, and the comment
 * is written in a box beside the spot, or in the panel's comment box, which hold the same draft. It owns the bridge to the pin script, the
 * two states (picking, a spot attached), and the pages a pin chip moves the frame to.
 *
 * Picking exists while the live version shows and the pin script has answered. Moving to another
 * drop or another page of it, a route change inside the page, previewing a version, a frame that
 * reloads or stops answering, all drop the spot; closing the viewer unmounts it.
 *
 * onClose is the viewer's close, for Esc pressed in the frame with nothing left to step out of;
 * onPinClicked hears a pin clicked on the website, from the keyboard or not, and whether the viewport
 * is wide: wide, the pin's card is held open beside it (onCardClicked) and the viewer rings the
 * comment in the thread; under 760px the viewer opens the comment in the sheet. onAttach hears a spot being
 * attached, and whether the viewport is wide: wide, a box opens beside the spot (the frame is asked
 * to report the draft pin's place, and the viewer draws the box there); under 760px the panel is a
 * sheet and the viewer opens it, so its comment box is there to write in. onSpotLost hears a spot
 * that went because its page did, a load or a route change, so text written for it can be shown kept.
 */
export function useCommentMode({ frame, drop, slug, preview, onClose, onPinClicked, onAttach, onSpotLost }: {
  frame: RefObject<HTMLIFrameElement | null>
  drop: Drop | undefined
  slug: string
  preview: Version | null
  onClose: () => void
  onPinClicked: (id: string, key: boolean, wide: boolean) => void
  onAttach: (wide: boolean) => void
  onSpotLost?: () => void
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

  const { setMode, onPicked, onKey, onClicked, onNavigated, setPins, focus, track, path, located, onFrameLoad: bridgeLoad } = bridge

  const hasSpot = attached !== null
  // Whether a spot is attached as of the last render, for a page change that takes it away.
  const spotNow = useRef(false)
  useLayoutEffect(() => {
    spotNow.current = hasSpot
  }, [hasSpot])
  const attachedNarrow = useRef(() => {})
  useLayoutEffect(() => {
    attachedNarrow.current = () => onAttach(false)
  }, [onAttach])
  const [wide, setWide] = useState(isWide)
  useEffect(() => {
    if (typeof window.matchMedia !== 'function') return
    const media = window.matchMedia(WIDE)
    const heard = () => {
      setWide(media.matches)
      // Narrowed with a spot attached: its box at the spot is gone, so the sheet's box is asked for.
      if (!media.matches && spotNow.current) attachedNarrow.current()
    }
    media.addEventListener('change', heard)
    return () => media.removeEventListener('change', heard)
  }, [])
  // What is drawn beside a pin is placed by that pin, which the frame reports while it is asked to:
  // the pin of the comment whose card is open, or the draft pin for the box at a spot.
  const [card, setCard] = useState<string | null>(null)
  const [page, setPage] = useState(0)
  const cardClick = useRef<((id: string, key: boolean) => void) | null>(null)
  const onCardClicked = useCallback((fn: ((id: string, key: boolean) => void) | null) => void (cardClick.current = fn), [])
  useEffect(() => {
    track(hasSpot && wide ? 'draft' : wide ? card : null)
  }, [hasSpot, wide, card, track])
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
      onAttach(isWide())
    })
    onKey((k) => {
      if (k === 'm') toggle()
      else if (!escape()) onClose()
    })
    onClicked((id, key) => {
      const wideNow = isWide()
      if (wideNow) cardClick.current?.(id, key)
      onPinClicked(id, key, wideNow)
    })
    // A route change inside the page (a single-page site) shows another page without a load: the
    // spot belonged to the page that was showing, so it goes, as it does on a load.
    onNavigated(() => {
      setPage((n) => n + 1)
      if (spotNow.current) onSpotLost?.()
      setPicking(false)
      setAttached(null)
    })
    return () => {
      onPicked(null)
      onKey(null)
      onClicked(null)
      onNavigated(null)
    }
  }, [onPicked, onKey, onClicked, onNavigated, toggle, escape, onClose, onPinClicked, onAttach, onSpotLost, setMode])

  // A reload or a move to another page starts over: whatever was selected is gone with the old page.
  const onFrameLoad = useCallback(() => {
    setPage((n) => n + 1)
    if (spotNow.current) onSpotLost?.()
    setPicking(false)
    setAttached(null)
    bridgeLoad()
  }, [bridgeLoad, onSpotLost])
  const clearSpot = useCallback(() => setAttached(null), [])
  // Only the spot that was posted: one picked while the post was sending stays attached.
  const posted = useCallback((sent: Anchor) => setAttached((a) => (a && a.anchor === sent ? null : a)), [])
  const spot = useMemo(() => (attached ? { anchor: attached.anchor, label: spotLabel(attached.anchor) } : null), [attached])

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
          attachment: spot,
          onClick: toggle,
          onClear: clearSpot,
          onPosted: posted,
        }
      : undefined,
    onFrameLoad,
    frameAt: frameAt ?? undefined,
    toggle,
    escape,
    spot: canPin ? spot : null,
    clearSpot,
    posted,
    wide,
    tracked: bridge.tracked,
    hovered: bridge.hovered,
    highlight: bridge.highlight,
    onPress: bridge.onPress,
    refocus: bridge.refocus,
    onCardClicked,
    setCard,
    page,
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
