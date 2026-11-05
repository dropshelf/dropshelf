/*
 * Loads the optional modules under src/extensions/<name>/index.ts, each of which registers into
 * lib/extend from its top level. It is imported first by main.tsx, so they register before the app
 * renders; with none present the glob matches nothing.
 */
import.meta.glob('../extensions/*/index.ts', { eager: true })
