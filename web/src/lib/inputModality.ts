/**
 * trackInputModality marks the root with how the reader last moved through the page: data-input is
 * "keyboard" after the Tab key and "pointer" after a mouse, pen or touch press (design-system.md,
 * Focus). The stylesheet hides focus rings while it is "pointer".
 *
 * The browser's own :focus-visible counts any key as keyboard use, so a reader who opens a drop with
 * the mouse and closes it with Escape found a ring on the card the focus went back to, and one who
 * pressed an arrow key on a tab they had clicked found a ring on the tab. Only Tab, the key that moves
 * the focus, switches to keyboard here, so someone working by keyboard still sees every ring.
 */
export function trackInputModality(root: HTMLElement = document.documentElement): () => void {
  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'Tab') root.dataset.input = 'keyboard'
  }
  const onPointer = () => {
    root.dataset.input = 'pointer'
  }
  document.addEventListener('keydown', onKey, true)
  document.addEventListener('pointerdown', onPointer, true)
  return () => {
    document.removeEventListener('keydown', onKey, true)
    document.removeEventListener('pointerdown', onPointer, true)
  }
}
