import '@testing-library/jest-dom/vitest'

// jsdom implements none of the pointer-capture and observer APIs that Radix menus and dialogs call,
// so a menu that opens in a browser throws here instead. Each shim is the smallest thing that answers
// the call, and ??= leaves a real implementation alone if jsdom ever grows one.
Element.prototype.hasPointerCapture ??= () => false
Element.prototype.setPointerCapture ??= () => {}
Element.prototype.releasePointerCapture ??= () => {}
Element.prototype.scrollIntoView ??= () => {}
window.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
}
