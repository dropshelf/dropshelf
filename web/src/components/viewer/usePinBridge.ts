import { useCallback, useEffect, useRef, useState, type RefObject } from 'react'
import type { Anchor } from '../../api/types'

export type { Anchor }

/** PinSpec is all the frame is told about a pinned comment: never its text or author (design 2026-10-24 section 6.4). */
export type PinSpec = { id: string; number: number; resolved: boolean; selector: string; tag: string; text: string; point?: { x: number; y: number } }
export type Picked = { anchor: Anchor; at: { left: number; top: number } }
export type Located = { found: boolean; visible: boolean }
export type PinKey = 'm' | 'Escape'

export type PinBridge = {
  /** null while the handshake runs, false when the frame never answered or the bridge is disabled. */
  available: boolean | null
  /** The frame's page key, from od:ready and od:navigated. */
  path: string | null
  located: Map<string, Located>
  setMode: (on: boolean) => void
  setPins: (pins: PinSpec[]) => void
  focus: (id: string) => void
  onPicked: (fn: ((p: Picked) => void) | null) => void
  onClicked: (fn: ((id: string) => void) | null) => void
  onKey: (fn: ((key: PinKey) => void) | null) => void
  /** The frame's onLoad: every load, a reload or a move to another page, starts the handshake again. */
  onFrameLoad: () => void
}

const HELLO_EVERY = 250
const GIVE_UP_AFTER = 2000

/**
 * usePinBridge is the viewer's side of the pin script's protocol (design 2026-10-24 section 6.2). It
 * says hello on every load of the frame until the script answers, gives up after 2 seconds (6.5), and
 * accepts a message only from the frame's own window and the drop's origin: the drop's JavaScript runs
 * beside the script and can post anything, so nothing else is trusted. What it sends the frame is ids,
 * numbers, resolved flags and selectors, never comment text. The mode and pins last set are sent again
 * whenever the frame answers, so a reload keeps them.
 */
export function usePinBridge(frame: RefObject<HTMLIFrameElement | null>, dropUrl: string, enabled: boolean): PinBridge {
  const origin = originOf(dropUrl)
  // What the handshake settled, and for which drop: a new origin, or the bridge turned off and on,
  // is unknown again until its frame answers.
  const settledFor = enabled && origin ? origin : ''
  const [settled, setSettled] = useState<{ for: string; value: boolean | null }>({ for: '', value: null })
  const setAvailable = useCallback((value: boolean | null) => setSettled({ for: settledFor, value }), [settledFor])
  const [path, setPath] = useState<string | null>(null)
  const [located, setLocated] = useState<Map<string, Located>>(() => new Map())
  const mode = useRef(false)
  const pins = useRef<PinSpec[]>([])
  const handlers = useRef<{ picked: ((p: Picked) => void) | null; clicked: ((id: string) => void) | null; key: ((k: PinKey) => void) | null }>({ picked: null, clicked: null, key: null })
  const ready = useRef(false)
  const timer = useRef<ReturnType<typeof setTimeout> | null>(null)

  const send = useCallback(
    (m: object) => {
      if (enabled && origin) frame.current?.contentWindow?.postMessage(m, origin)
    },
    [enabled, origin, frame],
  )
  const stop = () => {
    if (timer.current) clearTimeout(timer.current)
    timer.current = null
  }

  const onFrameLoad = useCallback(() => {
    stop()
    ready.current = false
    setAvailable(null)
    setLocated(new Map())
    if (!enabled || !origin) return
    const t0 = Date.now()
    const hello = () => {
      if (ready.current) return
      if (Date.now() - t0 >= GIVE_UP_AFTER) {
        setAvailable(false)
        return
      }
      send({ type: 'od:hello' })
      timer.current = setTimeout(hello, Math.min(HELLO_EVERY, GIVE_UP_AFTER - (Date.now() - t0)))
    }
    hello()
  }, [enabled, origin, send, setAvailable])

  useEffect(() => {
    if (!enabled || !origin) return
    const listen = (e: MessageEvent) => {
      if (e.origin !== origin || !frame.current || e.source !== frame.current.contentWindow) return
      const m = e.data as { type?: unknown } | null
      if (!m || typeof m !== 'object') return
      const d = m as Record<string, unknown>
      switch (d.type) {
        case 'od:ready':
          ready.current = true
          stop()
          setAvailable(true)
          setPath(typeof d.path === 'string' ? d.path : null)
          if (mode.current) send({ type: 'od:mode', on: true })
          if (pins.current.length) send({ type: 'od:pins', pins: pins.current })
          break
        case 'od:navigated':
          if (typeof d.path === 'string') setPath(d.path)
          break
        case 'od:located':
          if (Array.isArray(d.results)) {
            const results = d.results.filter((r): r is { id: unknown; found: unknown; visible: unknown } => typeof r === 'object' && r !== null && 'id' in r)
            setLocated(new Map(results.map((r) => [String(r.id), { found: !!r.found, visible: !!r.visible }])))
          }
          break
        case 'od:picked':
          // The drop's own JavaScript passes the checks above, so the shape is checked too: the anchor
          // goes to the server, which validates it, and the place is used to draw the box.
          if (isPlace(d.at) && typeof d.anchor === 'object' && d.anchor !== null) handlers.current.picked?.({ anchor: d.anchor as Anchor, at: { left: d.at.left, top: d.at.top } })
          break
        case 'od:clicked':
          handlers.current.clicked?.(String(d.id))
          break
        case 'od:key':
          if (d.key === 'm' || d.key === 'Escape') handlers.current.key?.(d.key)
          break
      }
    }
    window.addEventListener('message', listen)
    return () => {
      window.removeEventListener('message', listen)
      stop()
    }
  }, [enabled, origin, frame, send, setAvailable])

  const setMode = useCallback(
    (on: boolean) => {
      mode.current = on
      send({ type: 'od:mode', on })
    },
    [send],
  )
  const setPins = useCallback(
    (list: PinSpec[]) => {
      // Field by field, so nothing a caller adds to a spec ever reaches the frame.
      pins.current = list.map(({ id, number, resolved, selector, tag, text, point }) => ({ id, number, resolved, selector, tag, text, ...(point ? { point: { x: point.x, y: point.y } } : {}) }))
      send({ type: 'od:pins', pins: pins.current })
    },
    [send],
  )
  const focus = useCallback((id: string) => send({ type: 'od:focus', id }), [send])
  const onPicked = useCallback((fn: ((p: Picked) => void) | null) => void (handlers.current.picked = fn), [])
  const onClicked = useCallback((fn: ((id: string) => void) | null) => void (handlers.current.clicked = fn), [])
  const onKey = useCallback((fn: ((k: PinKey) => void) | null) => void (handlers.current.key = fn), [])

  const available = settledFor === '' ? false : settled.for === settledFor ? settled.value : null
  return { available, path, located, setMode, setPins, focus, onPicked, onClicked, onKey, onFrameLoad }
}

function isPlace(v: unknown): v is { left: number; top: number } {
  if (typeof v !== 'object' || v === null) return false
  const p = v as Record<string, unknown>
  return typeof p.left === 'number' && Number.isFinite(p.left) && typeof p.top === 'number' && Number.isFinite(p.top)
}

function originOf(url: string): string | null {
  try {
    return new URL(url).origin
  } catch {
    return null
  }
}
