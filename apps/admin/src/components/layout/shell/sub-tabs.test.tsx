// @vitest-environment jsdom
import { useState } from 'react'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { Tabs, TabsContent } from '@everstack/ui/components'
import { Segmented, SlidingTabsList, SlidingTabsTrigger, SUB_TAB_MARK } from '@everstack/ui/rows'
import { PageViews } from './page-views'

beforeEach(() => {
  vi.stubGlobal('matchMedia', () => ({ matches: false }))
  vi.spyOn(HTMLElement.prototype, 'offsetLeft', 'get').mockImplementation(function (this: HTMLElement) {
    return this.textContent === 'Code' ? 168 : 0
  })
  vi.spyOn(HTMLElement.prototype, 'offsetWidth', 'get').mockReturnValue(64)
  vi.spyOn(HTMLElement.prototype, 'offsetHeight', 'get').mockReturnValue(28)
})
afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

function Mode() {
  const [value, setValue] = useState('url')
  return (
    <Segmented
      label="Mode" value={value} onChange={setValue}
      options={[
        { value: 'url', label: 'URL' },
        { value: 'other', label: 'Unavailable', disabled: true },
        { value: 'code', label: 'Code' },
      ]}
    />
  )
}

function mark(group: HTMLElement) {
  return group.querySelector<HTMLElement>(':scope > [aria-hidden="true"]')!
}

it('uses the same pill as page views and leads with the edge in the direction of travel', async () => {
  render(<>
    <Mode />
    <PageViews label="View" tabs={[{ key: 'one', label: 'First' }]} value="one" onChange={vi.fn()} />
  </>)
  const group = screen.getByRole('radiogroup', { name: 'Mode' })
  const pill = mark(group)
  expect(pill.className).toBe(SUB_TAB_MARK)
  await waitFor(() => expect(mark(screen.getByRole('tablist'))?.className).toBe(pill.className))
  expect(pill.style.transition).toBe('none')
  Object.defineProperties(group, { clientWidth: { value: 120 }, scrollWidth: { value: 232 } })
  const url = screen.getByRole('radio', { name: 'URL' })
  const code = screen.getByRole('radio', { name: 'Code' })
  fireEvent.keyDown(url, { key: 'ArrowRight' })
  expect(code.getAttribute('aria-checked')).toBe('true')
  expect(code.tabIndex).toBe(0)
  expect(url.tabIndex).toBe(-1)
  expect(document.activeElement).toBe(code)
  expect(pill.style.transition).toMatch(/^--tab-r 200ms.*--tab-l 340ms/)
  expect(pill.style.getPropertyValue('--tab-r')).toBe('232px')
  expect(group.scrollLeft).toBe(112)
  fireEvent.keyDown(code, { key: 'Home' })
  expect(document.activeElement).toBe(url)
  expect(pill.style.transition).toMatch(/^--tab-l 200ms.*--tab-r 340ms/)
  expect(group.scrollLeft).toBe(0)
  fireEvent.keyDown(url, { key: 'End' })
  fireEvent.keyDown(code, { key: 'ArrowDown' })
  expect(document.activeElement).toBe(url)
})

it('updates without motion when the user prefers reduced motion', () => {
  vi.stubGlobal('matchMedia', () => ({ matches: true }))
  render(<Mode />)
  fireEvent.click(screen.getByRole('radio', { name: 'Code' }))
  const pill = mark(screen.getByRole('radiogroup'))
  expect(pill.style.getPropertyValue('--tab-l')).toBe('168px')
  expect(pill.style.transition).toBe('none')
})

it('retains Radix panel relationships when a tab changes', async () => {
  render(
    <Tabs defaultValue="url">
      <SlidingTabsList aria-label="View">
        <SlidingTabsTrigger value="url">URL</SlidingTabsTrigger>
        <SlidingTabsTrigger value="code">Code</SlidingTabsTrigger>
      </SlidingTabsList>
      <TabsContent value="url">Endpoint</TabsContent>
      <TabsContent value="code">Source</TabsContent>
    </Tabs>,
  )
  const code = screen.getByRole('tab', { name: 'Code' })
  fireEvent.mouseDown(code, { button: 0 })
  const pill = mark(screen.getByRole('tablist'))
  await waitFor(() => expect(pill.style.getPropertyValue('--tab-l')).toBe('168px'))
  expect(code.getAttribute('aria-controls')).toBe(screen.getByRole('tabpanel').id)
  expect(screen.getByRole('tabpanel').textContent).toBe('Source')
})
