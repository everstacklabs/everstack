// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { ResponsiveTable, type ColumnConfig } from './table'

const observers: { node?: Element; notify: () => void; disconnect: ReturnType<typeof vi.fn> }[] = []
afterEach(() => { cleanup(); vi.restoreAllMocks(); vi.unstubAllGlobals(); observers.length = 0 })

it('measures each newly mounted viewport after empty and filtered states', async () => {
  let width = 800
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => width)
  vi.stubGlobal('ResizeObserver', class {
    entry: (typeof observers)[number]
    constructor(notify: () => void) {
      this.entry = { notify, disconnect: vi.fn() }
      observers.push(this.entry)
    }
    observe(node: Element) { this.entry.node = node }
    disconnect() { this.entry.disconnect() }
  })
  const columns: ColumnConfig<{ name: string }>[] = [{ id: 'name', header: 'Name', width: 200, sizing: 'fluid', accessor: 'name' }]
  const props = { columns, minTableWidth: '0px', enableColumnPersistence: false }
  const { container, rerender } = render(<ResponsiveTable {...props} data={[]} />)
  expect(observers).toHaveLength(0)
  rerender(<ResponsiveTable {...props} data={[{ name: 'First' }]} />)
  await waitFor(() => expect(observers).toHaveLength(1))
  const first = observers[0]
  expect(first.node?.isConnected).toBe(true)
  expect(container.querySelector<HTMLElement>('[style*="grid-template-columns"]')?.style.width).toBe('100%')
  rerender(<ResponsiveTable {...props} data={[]} />)
  expect(first.disconnect).toHaveBeenCalledOnce()
  expect(first.node?.isConnected).toBe(false)
  width = 100
  rerender(<ResponsiveTable {...props} data={[{ name: 'Returned' }]} />)
  await waitFor(() => expect(observers).toHaveLength(2))
  expect(observers[1].node?.isConnected).toBe(true)
  expect(observers[1].node).not.toBe(first.node)
  expect(screen.getByText('Scroll horizontally for more')).toBeTruthy()
})
