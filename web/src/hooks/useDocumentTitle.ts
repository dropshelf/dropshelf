import { useEffect } from 'react'

/** useDocumentTitle names the tab while the screen is up, and gives the old name back when it goes. */
export function useDocumentTitle(title: string) {
  useEffect(() => {
    const before = document.title
    document.title = title
    return () => {
      document.title = before
    }
  }, [title])
}
