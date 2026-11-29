import { render } from '@testing-library/react'
import { expect, test } from 'vitest'
import { pictureOf } from '../../lib/picture'
import DropPicture from './DropPicture'

test('draws the drop’s shapes as a decorative SVG, with both themes’ colours on it', () => {
  const { container } = render(<DropPicture slug="field-notes" />)
  const root = container.firstElementChild as HTMLElement
  const pic = pictureOf('field-notes')
  expect(root).toHaveAttribute('aria-hidden', 'true')
  expect(root.querySelectorAll('svg .drop-picture-shape')).toHaveLength(pic.shapes.length)
  expect(root.style.getPropertyValue('--gl1')).toBe(pic.light[1])
  expect(root.style.getPropertyValue('--gd1')).toBe(pic.dark[1])
})

test('fills paint from the palette and lines stay thin at any size', () => {
  const { container } = render(<DropPicture slug="field-notes" />)
  const shapes = [...container.querySelectorAll('.drop-picture-shape > *')] as SVGElement[]
  const filled = shapes.filter((s) => s.style.fill.startsWith('var(--gp'))
  const lined = shapes.filter((s) => s.style.stroke.startsWith('var(--gp'))
  expect(filled.length).toBeGreaterThan(0)
  expect(lined.length).toBeGreaterThan(0)
  for (const s of lined) {
    expect(s.getAttribute('fill')).toBe('none')
    expect(s.getAttribute('vector-effect')).toBe('non-scaling-stroke')
  }
})

test('is shapes only, with no words on it', () => {
  const { container } = render(<DropPicture slug="field-notes" />)
  expect(container.textContent).toBe('')
})

test('the shapes drift on the card’s hover and focus only when asked to', () => {
  const still = render(<DropPicture slug="field-notes" />)
  for (const g of still.container.querySelectorAll('.drop-picture-shape')) expect(g.getAttribute('class')).not.toMatch(/group-hover\/card:/)
  still.unmount()
  const moving = render(<DropPicture slug="field-notes" drift />)
  for (const g of moving.container.querySelectorAll('.drop-picture-shape')) {
    expect(g.getAttribute('class')).toMatch(/group-hover\/card:/)
    expect(g.getAttribute('class')).toMatch(/group-has-\[:focus-visible\]\/card:/)
    expect(g.getAttribute('class')).toMatch(/motion-reduce:/)
  }
})
