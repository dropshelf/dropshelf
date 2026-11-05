import { fireEvent, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'
import DropBar from './DropBar'
import { FolderDropProvider } from './FolderDropProvider'
import { meterOf } from '../lib/usage'
import { instance } from '../test/fixtures'
import { renderApp } from '../test/render'

function mount(usage = { drops: meterOf(11, 100), storage: meterOf(99e6, 2 ** 30) }) {
  const onChoose = vi.fn()
  const onManage = vi.fn()
  renderApp(
    <FolderDropProvider enabled onDrop={() => {}}>
      <DropBar instance={instance} usage={usage} onChoose={onChoose} onManage={onManage} />
    </FolderDropProvider>,
  )
  return { onChoose, onManage }
}

test('the bar is a section named New drop with the headline, the button and the rule', async () => {
  const { onChoose } = mount()
  const bar = screen.getByRole('region', { name: 'New drop' })
  expect(bar).toHaveTextContent('Drop a folder here, or')
  expect(bar).toHaveTextContent('index.html at the top · up to 100 MB')
  await userEvent.click(screen.getByRole('button', { name: 'Choose folder' }))
  expect(onChoose).toHaveBeenCalled()
})

test('while a folder is dragged the bar says where it lands', () => {
  mount()
  fireEvent.dragEnter(document.body, { dataTransfer: { types: ['Files'], items: [], files: [] } })
  expect(screen.getByRole('region', { name: 'New drop' })).toHaveTextContent('Drop to put it online')
})

test('at the drop limit the bar becomes the message, with one way forward', async () => {
  const { onManage } = mount({ drops: meterOf(100, 100), storage: meterOf(1, 2 ** 30) })
  const bar = screen.getByRole('region', { name: 'New drop' })
  expect(bar).toHaveTextContent('100 of 100 drops. Delete one to drop another.')
  expect(screen.queryByRole('button', { name: 'Choose folder' })).not.toBeInTheDocument()
  await userEvent.click(screen.getByRole('button', { name: 'Choose what to delete' }))
  expect(onManage).toHaveBeenCalled()
})

test('with storage full the bar says so', () => {
  mount({ drops: meterOf(3, 100), storage: meterOf(2 ** 30, 2 ** 30) })
  expect(screen.getByRole('region', { name: 'New drop' })).toHaveTextContent('Storage is full, 1 GB of 1 GB.')
})
