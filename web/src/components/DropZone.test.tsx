import { fireEvent, render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import DropZone from './DropZone'

// jsdom implements neither DataTransfer nor the entry API behind it, so the drag data store is a
// plain object here. webkitGetAsEntry answers null on purpose: that is what Chrome does for a
// DataTransfer put together by a script (Task 5), and it is the fallback path this zone leans on.
type Item = { kind: string; webkitGetAsEntry: () => FileSystemEntry | null; getAsFile: () => File | null }

function fileItem(file: File): Item {
  return { kind: 'file', webkitGetAsEntry: () => null, getAsFile: () => file }
}

function dragData(init: { types?: string[]; items?: Item[]; files?: File[] }): DataTransfer {
  return { types: init.types ?? [], items: init.items ?? [], files: init.files ?? [] } as unknown as DataTransfer
}

function fileDrag(files: File[]): DataTransfer {
  return dragData({ types: ['Files'], items: files.map(fileItem), files })
}

test('is a labelled button that opens the folder picker', async () => {
  const onCollect = vi.fn()
  render(<DropZone onCollect={onCollect} />)
  const zone = screen.getByRole('button', { name: /drag a folder or \.zip here/i })
  const folderInput = screen.getByTestId('folder-input') as HTMLInputElement
  const click = vi.spyOn(folderInput, 'click')
  await userEvent.click(zone)
  expect(click).toHaveBeenCalled()
  expect(folderInput).toHaveAttribute('webkitdirectory')
})

test('a chosen zip in the file picker is collected as a zip', async () => {
  const onCollect = vi.fn()
  render(<DropZone onCollect={onCollect} />)
  const fileInput = screen.getByTestId('file-input') as HTMLInputElement
  const zip = new File([new Uint8Array(3)], 'site.zip', { type: 'application/zip' })
  await userEvent.upload(fileInput, zip)
  expect(onCollect).toHaveBeenCalledWith(expect.objectContaining({ kind: 'zip' }))
})

test('a drop is collected and the zone reflects drag state', async () => {
  const onCollect = vi.fn()
  render(<DropZone onCollect={onCollect} />)
  const zone = screen.getByRole('button', { name: /drag a folder/i })
  fireEvent.dragOver(zone, { dataTransfer: dragData({ types: ['Files'] }) })
  expect(zone).toHaveAttribute('data-dragging', 'true')
  const file = new File(['x'], 'index.html')
  fireEvent.drop(zone, { dataTransfer: fileDrag([file]) })
  await vi.waitFor(() => expect(onCollect).toHaveBeenCalledWith(expect.objectContaining({ kind: 'files', hasIndex: true })))
  expect(zone).toHaveAttribute('data-dragging', 'false')
})

test('leaving the zone clears the drag state, moving onto its own text does not', () => {
  render(<DropZone onCollect={vi.fn()} />)
  const zone = screen.getByRole('button', { name: /drag a folder/i })
  const dt = dragData({ types: ['Files'] })
  fireEvent.dragEnter(zone, { dataTransfer: dt })
  expect(zone).toHaveAttribute('data-dragging', 'true')
  // Crossing onto a child of the zone, which is most of its area: the child's dragenter first, then
  // the zone's own dragleave. Clearing the highlight there would flicker for the whole drag.
  fireEvent.dragEnter(zone.firstElementChild!, { dataTransfer: dt })
  fireEvent.dragLeave(zone, { dataTransfer: dt })
  expect(zone).toHaveAttribute('data-dragging', 'true')
  fireEvent.dragLeave(zone, { dataTransfer: dt })
  expect(zone).toHaveAttribute('data-dragging', 'false')
})

test('a drag that carries no files neither highlights the zone nor collects anything', () => {
  const onCollect = vi.fn()
  render(<DropZone onCollect={onCollect} />)
  const zone = screen.getByRole('button', { name: /drag a folder/i })
  const text = dragData({ types: ['text/plain'], items: [{ kind: 'string' } as unknown as Item] })
  fireEvent.dragOver(zone, { dataTransfer: text })
  expect(zone).toHaveAttribute('data-dragging', 'false')
  fireEvent.drop(zone, { dataTransfer: text })
  expect(onCollect).not.toHaveBeenCalled()
})

test('a file the browser will not read is reported rather than thrown away', async () => {
  const onCollect = vi.fn()
  render(<DropZone onCollect={onCollect} />)
  const zone = screen.getByRole('button', { name: /drag a folder/i })
  const unreadable = {
    isFile: true,
    isDirectory: false,
    name: 'index.html',
    fullPath: '/index.html',
    file: (_ok: (f: File) => void, err: (e: Error) => void) => queueMicrotask(() => err(new DOMException('The file is not readable', 'NotReadableError'))),
  } as unknown as FileSystemEntry
  const item: Item = { kind: 'file', webkitGetAsEntry: () => unreadable, getAsFile: () => new File(['x'], 'index.html') }
  fireEvent.drop(zone, { dataTransfer: dragData({ types: ['Files'], items: [item] }) })
  expect(await screen.findByRole('alert')).toHaveTextContent(/could not be read/i)
  expect(onCollect).not.toHaveBeenCalled()
  // The zone has to come back: a failed read leaves the reader with something to try again.
  expect(zone).toBeEnabled()
})
