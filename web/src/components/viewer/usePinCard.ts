import { useCallback, useEffect, useLayoutEffect, useRef, useState, type FocusEvent } from 'react'
import type { PinBridge } from './usePinBridge'

/**
 * How long the pointer rests on a pin before its card opens: no time. With any wait the card felt late,
 * since the page still has to say where the pin is and the card fades in. A pointer that only passes
 * over a pin leaves a card that closes by itself a moment later.
 */
export const OPEN_AFTER = 0
/**
 * How long a card stays once the pointer is on neither its pin nor the card: 50 ms, so a pointer that
 * leaves the pin by a corner still reaches the card. The gap between the two counts as the card.
 */
export const CROSS_WITHIN = 50

/** How long a marker's report of the focus it was handed back is waited for. */
const HANDED_BACK = 1000

export type PinCardApi = {
  /** The comment whose card is open, or null. */
  id: string | null
  held: boolean
  /** Put the focus in the reply box: the pin was pressed from the keyboard. */
  /** Not 0 when the pin was pressed from the keyboard, and a new number each time it is: the focus goes into the reply box. */
  focusReply: number
  /** For the card's root: the pointer and the focus being in the card keep it open. */
  cardProps: { onPointerEnter: () => void; onPointerLeave: () => void; onFocus: () => void; onBlur: (e: FocusEvent) => void }
  close: (opts?: { refocus?: boolean }) => void
}

type Card = { id: string; held: boolean; focusReply: number }

/**
 * usePinCard decides which pin's comment is shown beside it. A card opens as soon as the pointer
 * is on a pin or its marker has the keyboard's focus, and on a click or a tap, which also holds it
 * open. One card at a time.
 *
 * A card that is not held stays while the pointer is on its pin or on the card, while the focus is
 * in the card, and, once the reader has been in it, while its reply holds text; off both, it
 * closes 50 ms later. A reply left earlier does not keep a card the pointer
 * only opened in passing. A held card stays until it is closed, a press lands anywhere else, on the
 * website or on the dashboard, or another pin is clicked; a press does not close a card whose reply
 * holds text. A card
 * closes when its comment has no pin on the page any more, and when cards are turned off.
 *
 * close with refocus hands the keyboard's focus back to the marker. The marker then reports that
 * focus as a hover, which does not open the card again.
 */
// The focus is looked for where it is, not remembered from what was heard: an element removed with
// the focus in it, as a reply's box is once the reply is sent, is not heard losing it.
const focused = () => document.activeElement?.closest?.('[data-pin-card]') != null

export function usePinCard({ enabled, hovered, hasText, onPage, onClicked, onPress, refocus }: {
  /** False while picking, while a box at a spot is open, below 760px, or in a preview. */
  enabled: boolean
  hovered: string | null
  /** Whether the reply draft for this comment holds text. */
  hasText: (id: string) => boolean
  /** Whether this comment still has a pin on the frame's page. */
  onPage: (id: string) => boolean
  onClicked: PinBridge['onClicked']
  onPress: PinBridge['onPress']
  refocus: (id: string) => void
}): PinCardApi {
  const [card, setCard] = useState<Card | null>(null)
  // Turned off, or its pin gone from the page: adjusted while rendering, so no frame shows it.
  if (card && (!enabled || !onPage(card.id))) setCard(null)

  const over = useRef(false)
  // Whether the focus has been in the card since it opened: what makes its reply's text keep it.
  const used = useRef(false)
  // How many times a pin has been pressed from the keyboard.
  const asked = useRef(0)
  const openTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const closeTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  // The marker the focus was handed back to: its focus, which the frame reports as a hover within a
  // moment, is not a wish to see the card again. Once that hover has come and gone, or a second has
  // passed without it, a hover counts again.
  const handedBack = useRef<{ id: string; seen: boolean; at: number } | null>(null)
  const latest = useRef({ card, hovered, hasText, onPage, enabled, refocus })
  useLayoutEffect(() => {
    latest.current = { card, hovered, hasText, onPage, enabled, refocus }
  })

  const shut = useCallback(() => {
    clearTimeout(openTimer.current)
    clearTimeout(closeTimer.current)
    over.current = false
    used.current = false
    setCard(null)
  }, [])
  // Closes in a moment unless something holds the card.
  const closeSoon = useCallback(() => {
    clearTimeout(closeTimer.current)
    closeTimer.current = setTimeout(() => {
      const { card: c, hovered: h, hasText: text } = latest.current
      if (!c || c.held || h === c.id || over.current || focused() || (used.current && text(c.id))) return
      shut()
    }, CROSS_WITHIN)
  }, [shut])

  useEffect(() => {
    clearTimeout(openTimer.current)
    const back = handedBack.current
    if (back && (Date.now() - back.at > HANDED_BACK || (hovered !== back.id && back.seen))) handedBack.current = null
    else if (back && hovered === back.id) {
      back.seen = true
      return
    }
    const { card: c, hasText: text, onPage: there } = latest.current
    if (!enabled) return
    if (hovered === null) {
      if (c && !c.held) closeSoon()
      return
    }
    if (c?.id === hovered) {
      clearTimeout(closeTimer.current)
      return
    }
    // A card that is held, in use or holding words is not taken away by a hover elsewhere.
    if (c && (c.held || focused() || (used.current && text(c.id)))) return
    if (!there(hovered)) return
    openTimer.current = setTimeout(() => {
      clearTimeout(closeTimer.current)
      over.current = false
      used.current = false
      setCard({ id: hovered, held: false, focusReply: 0 })
    }, OPEN_AFTER)
  }, [hovered, enabled, closeSoon])

  // A reply that is emptied, or posted, lets go of a card nothing else holds.
  const text = card ? hasText(card.id) : false
  useEffect(() => {
    if (!text) closeSoon()
  }, [text, closeSoon])

  useEffect(() => {
    onClicked((id, key) => {
      const now = latest.current
      if (!now.enabled || !now.onPage(id)) return
      // A click in the page gives the frame the focus first. One that comes while the focus is in
      // another pin's card is not the reader's, and does not take that card away.
      if (now.card && now.card.id !== id && focused()) return
      clearTimeout(openTimer.current)
      clearTimeout(closeTimer.current)
      handedBack.current = null
      if (now.card?.id !== id) {
        over.current = false
        used.current = false
      }
      if (key) asked.current += 1
      setCard({ id, held: true, focusReply: key ? asked.current : 0 })
    })
    // A press on the website, outside every marker.
    onPress(() => {
      const { card: c, hasText: has } = latest.current
      if (c && !((c.held || used.current) && has(c.id))) shut()
    })
    return () => {
      onClicked(null)
      onPress(null)
    }
  }, [onClicked, onPress, shut])

  // A press on the dashboard outside the card closes a held one, as a press on the website does.
  const held = card?.held === true
  useEffect(() => {
    if (!held) return
    const down = (e: Event) => {
      const { card: c, hasText: has } = latest.current
      if (!c || (e.target as Element | null)?.closest?.('[data-pin-card]') || has(c.id)) return
      shut()
    }
    document.addEventListener('pointerdown', down, true)
    return () => document.removeEventListener('pointerdown', down, true)
  }, [held, shut])

  useEffect(
    () => () => {
      clearTimeout(openTimer.current)
      clearTimeout(closeTimer.current)
    },
    [],
  )

  const close = useCallback(
    (opts?: { refocus?: boolean }) => {
      const { card: c, refocus: back } = latest.current
      shut()
      if (c && opts?.refocus) {
        handedBack.current = { id: c.id, seen: false, at: Date.now() }
        back(c.id)
      }
    },
    [shut],
  )
  const onPointerEnter = useCallback(() => {
    over.current = true
    clearTimeout(closeTimer.current)
  }, [])
  const onPointerLeave = useCallback(() => {
    over.current = false
    closeSoon()
  }, [closeSoon])
  const onFocus = useCallback(() => {
    used.current = true
    clearTimeout(closeTimer.current)
  }, [])
  const onBlur = useCallback(
    (e: FocusEvent) => {
      if (e.currentTarget.contains(e.relatedTarget as Node | null)) return
      closeSoon()
    },
    [closeSoon],
  )

  const shown = card && enabled && onPage(card.id) ? card : null
  return { id: shown?.id ?? null, held: shown?.held ?? false, focusReply: shown?.focusReply ?? 0, cardProps: { onPointerEnter, onPointerLeave, onFocus, onBlur }, close }
}
