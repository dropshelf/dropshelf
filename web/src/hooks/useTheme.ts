import { useEffect, useSyncExternalStore } from 'react'
import { useStored, type Codec } from './useStored'

export type Theme = 'light' | 'dark' | 'system'

const QUERY = '(prefers-color-scheme: dark)'

// The bare word, so that the key holds the same spelling the design pages and index.html's
// before-paint script read.
const codec: Codec<Theme> = {
  read: (raw) => (raw === 'light' || raw === 'dark' || raw === 'system' ? raw : undefined),
  write: (v) => v,
}

// The operating system's preference as an external store: matchMedia is the source, its change
// event the subscription, and jsdom, which has no matchMedia, reads as light.
function subscribe(onChange: () => void): () => void {
  if (typeof matchMedia !== 'function') return () => {}
  const mq = matchMedia(QUERY)
  mq.addEventListener('change', onChange)
  return () => mq.removeEventListener('change', onChange)
}

function snapshot(): boolean {
  return typeof matchMedia === 'function' && matchMedia(QUERY).matches
}

/**
 * useTheme is the person's choice of Light, Dark or System, remembered under `od.theme`, and the
 * `dark` class on the root element that every token switches on. System follows the operating
 * system and keeps following it while it is the choice. The first paint is handled by the inline
 * script in index.html, which reads the same key, so this hook only has to agree with it.
 */
export function useTheme(): { theme: Theme; setTheme: (t: Theme) => void; dark: boolean } {
  const [theme, setTheme] = useStored<Theme>('od.theme', 'system', codec)
  const system = useSyncExternalStore(subscribe, snapshot, () => false)
  const dark = theme === 'dark' || (theme === 'system' && system)

  useEffect(() => {
    document.documentElement.classList.toggle('dark', dark)
  }, [dark])

  return { theme, setTheme, dark }
}
