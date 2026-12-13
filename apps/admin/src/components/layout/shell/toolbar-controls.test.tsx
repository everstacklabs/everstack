// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { FilterMenu, type FilterDimension } from './toolbar-controls'

afterEach(cleanup)
const dimensions: FilterDimension[] = [
  { key: 'model', label: 'Model', value: 'gpt', options: [{ value: 'gpt', label: 'GPT' }], onChange: vi.fn() },
  { key: 'status', label: 'Status', value: 'ready', options: [{ value: 'ready', label: 'Ready' }], onChange: vi.fn() },
]
it.each([true, false])('names active filters and keeps their count outside the compact label (%s)', (compact) => {
  render(<FilterMenu compact={compact} dimensions={dimensions} />)
  const trigger = screen.getByRole('button', { name: 'Filter 2 active' })
  expect(trigger.hasAttribute('aria-label')).toBe(false)
  const count = screen.getByText('2', { exact: false, selector: '.tabular-nums' })
  expect(count.className).not.toMatch(/hidden|sr-only/)
  expect(count.parentElement).toBe(trigger)
  expect(count.className).toContain('shrink-0')
})
it('omits the count when no filters are active', () => {
  render(<FilterMenu compact dimensions={dimensions.map((d) => ({ ...d, value: undefined }))} />)
  expect(screen.getByRole('button', { name: 'Filter' })).toBeTruthy()
  expect(screen.queryByText(/active/)).toBeNull()
})
