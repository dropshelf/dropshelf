export type Box = { left: number; top: number; width: number; height: number }
export type Side = 'below-right' | 'below-left' | 'above-right' | 'above-left'

/** How far a container may move before its Send waits: a press aimed at the old place must not land. */
const JUMP = 24

/**
 * Where a box of this size goes for a pin. pin is in the frame's viewport; frame and stage are in the
 * layer's coordinates. Below and to the right by default, 8px away, flipped where it would leave the
 * stage and fits on the other side, or has more room there when it fits on neither, then held inside
 * the stage. The stage, not the frame, is the limit: beside a narrow frame the box may lie over the
 * stage around it.
 */
export function place(pin: Box, frame: Box, stage: Box, size: { width: number; height: number }, gap = 8): { left: number; top: number; side: Side } {
  const pinLeft = frame.left + pin.left
  const pinTop = frame.top + pin.top
  const right = stage.left + stage.width
  const bottom = stage.top + stage.height
  // The room on each side of the pin, less the gap.
  const roomRight = right - (pinLeft + pin.width + gap)
  const roomLeft = pinLeft - gap - stage.left
  const roomBelow = bottom - (pinTop + pin.height + gap)
  const roomAbove = pinTop - gap - stage.top
  const toLeft = size.width > roomRight && roomLeft > roomRight
  const above = size.height > roomBelow && roomAbove > roomBelow
  let left = toLeft ? pinLeft - gap - size.width : pinLeft + pin.width + gap
  let top = above ? pinTop - gap - size.height : pinTop + pin.height + gap
  // The start of the box wins over its end, so its first line and its left edge are never cut off.
  left = Math.max(stage.left, Math.min(left, right - size.width))
  top = Math.max(stage.top, Math.min(top, bottom - size.height))
  return { left, top, side: `${above ? 'above' : 'below'}-${toLeft ? 'left' : 'right'}` }
}

/** A pin that left the frame's view, pulled back to the nearest point of the frame's edge. */
export function holdAtEdge(pin: Box, frame: Box): Box {
  return {
    ...pin,
    left: Math.max(0, Math.min(pin.left, frame.width - pin.width)),
    top: Math.max(0, Math.min(pin.top, frame.height - pin.height)),
  }
}

/** Whether the container is more than 24px from where it last rested: Send waits 300 ms after it. */
export function jumped(prev: { left: number; top: number } | null, next: { left: number; top: number }): boolean {
  return prev !== null && Math.hypot(next.left - prev.left, next.top - prev.top) > JUMP
}
