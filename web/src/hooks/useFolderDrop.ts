import { createContext, useContext, type DragEvent as ReactDragEvent } from 'react'

export type Bind = {
  onDragEnter: (e: ReactDragEvent) => void
  onDragOver: (e: ReactDragEvent) => void
  onDragLeave: (e: ReactDragEvent) => void
  onDrop: (e: ReactDragEvent) => void
}

export type FolderDropState = { dragging: boolean; over: string | null; bind: (slug: string) => Bind }

export const FolderDropContext = createContext<FolderDropState>({
  dragging: false,
  over: null,
  bind: () => ({ onDragEnter: () => {}, onDragOver: () => {}, onDragLeave: () => {}, onDrop: () => {} }),
})

/** useFolderDrop reads the drag state and binds a card or row as a target. Outside a provider it is inert. */
export function useFolderDrop(): FolderDropState {
  return useContext(FolderDropContext)
}
