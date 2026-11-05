import { useCallback, useState } from 'react'

export type Codec<T> = { read: (raw: string) => T | undefined; write: (v: T) => string }

/** booleanCodec accepts only "true" and "false", so a stored value of another shape is ignored. */
export const booleanCodec: Codec<boolean> = { read: (raw) => (raw === 'true' ? true : raw === 'false' ? false : undefined), write: (v) => String(v) }

const json: Codec<unknown> = {
  read: (raw) => {
    try {
      return JSON.parse(raw)
    } catch {
      return undefined
    }
  },
  write: (v) => JSON.stringify(v),
}

/** jsonCodec is the default: the value as JSON. One shared object, so the setter's identity is stable. */
function jsonCodec<T>(): Codec<T> {
  return json as Codec<T>
}

/**
 * useStored is a piece of state remembered per person in localStorage: the theme, whether the
 * sidebar is open, the grid or list choice, the deploy dialog's defaults. Every read and write is
 * guarded, because storage is absent or refuses in a private window or with site data blocked, and
 * a remembered convenience is never worth a page that does not render: without storage the hook is
 * ordinary state that starts from `initial`.
 *
 * The codec decides how the value is spelled in storage. JSON is the default; the theme passes a
 * raw-string codec so that `od.theme` holds `dark` exactly as the design pages write it, and the two
 * sites share one choice.
 */
export function useStored<T>(key: string, initial: T, codec: Codec<T> = jsonCodec<T>()): [T, (v: T) => void] {
  const [value, setValue] = useState<T>(() => {
    try {
      const raw = localStorage.getItem(key)
      if (raw === null) return initial
      const read = codec.read(raw)
      return read === undefined ? initial : read
    } catch {
      return initial
    }
  })
  const set = useCallback(
    (v: T) => {
      setValue(v)
      try {
        localStorage.setItem(key, codec.write(v))
      } catch {
        // Storage refused: the choice holds for this page and is forgotten on the next.
      }
    },
    [key, codec],
  )
  return [value, set]
}
