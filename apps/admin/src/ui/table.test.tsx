// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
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
  expect(screen.queryByText('Scroll horizontally for more')).toBeNull()
  expect(screen.getByText('Returned').closest('[data-slot="table-record"]')).toBeTruthy()
})

it('preserves actions, expansion, sorting and selection when a table becomes records in a narrow pane', () => {
  let width = 360
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockImplementation(() => width)
  vi.stubGlobal('ResizeObserver', class {
    constructor(notify: () => void) {
      observers.push({ notify, disconnect: vi.fn() })
    }
    observe() {}
    unobserve() {}
    disconnect() {}
  })
  const action = vi.fn()
  const select = vi.fn()
  const sort = vi.fn()
  const open = vi.fn()
  const rows = [{ id: 'a', state: 'Idle', name: 'my-test-agent' }, { id: 'b', state: 'Sleeping', name: 'fond-fox' }]
  const columns: ColumnConfig<typeof rows[number]>[] = [
    { id: 'state', header: 'State', sizing: 'fluid', accessor: 'state', sortable: true },
    { id: 'name', header: 'Sandbox', accessor: 'name', mobilePrimary: true },
    ...Array.from({ length: 5 }, (_, i) => ({ id: 'field' + i, header: 'Detail ' + i, render: () => String(i) })),
    { id: 'actions', header: '', render: (row) => <button onClick={() => action(row.id)}>Wake {row.name}</button> },
  ]
  const { container } = render(
    <ResponsiveTable columns={columns} data={rows} rowKey={(row) => row.id} enableSelection
      onSelectionChange={select} onRowClick={open} onSortChange={sort} enableColumnPersistence={false} />
  )
  const first = container.querySelector('[data-slot="table-record"]')!
  expect(first.querySelector('[data-record-field]')?.textContent).toBe('my-test-agent')
  expect(first.querySelector('details')?.textContent).toContain('Detail 4')
  fireEvent.click(first.querySelector('summary')!)
  fireEvent.click(screen.getByRole('button', { name: 'Wake fond-fox' }))
  expect(action).toHaveBeenCalledWith('b')
  fireEvent.click(screen.getByRole('checkbox', { name: 'Select row 1' }))
  expect(select).toHaveBeenCalledWith(new Set(['a']))
  fireEvent.click(screen.getByRole('checkbox', { name: 'Select all' }))
  expect(select).toHaveBeenCalledWith(new Set(['a', 'b']))
  const picker = screen.getByRole('combobox', { name: 'Sort rows' })
  fireEvent.change(picker, { target: { value: 'desc:state' } })
  expect(sort).toHaveBeenLastCalledWith('state', 'desc')
  fireEvent.change(picker, { target: { value: '' } })
  expect(sort).toHaveBeenLastCalledWith('state', null)
  expect(open).not.toHaveBeenCalled()
  fireEvent.click(screen.getByText('Idle'))
  expect(open).toHaveBeenCalledWith(rows[0])
  width = 768
  act(() => observers[0].notify())
  expect(container.querySelector('[data-slot="table-record"]')).toBeTruthy()
  width = 1100
  act(() => observers[0].notify())
  expect(container.querySelector('[data-slot="table-record"]')).toBeNull()
  expect(screen.getByText('my-test-agent')).toBeTruthy()
  expect(screen.queryByRole('combobox', { name: 'Sort rows' })).toBeNull()
})

it('fits flexible columns in the available space without shrinking fixed actions', () => {
  vi.spyOn(HTMLElement.prototype, 'clientWidth', 'get').mockReturnValue(1032)
  vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} })
  const columns: ColumnConfig<{ name: string }>[] = [
    { id: 'name', header: 'Sandbox', accessor: 'name', width: 600, minWidth: 220, sizing: 'fluid' },
    { id: 'state', header: 'State', width: 420, minWidth: 160, render: () => 'Sleeping' },
    { id: 'actions', header: '', width: 132, sizing: 'fixed', render: () => 'Wake' },
  ]
  const { container } = render(
    <ResponsiveTable columns={columns} data={[{ name: 'fond-fox' }]} enableColumnPersistence={false} />
  )
  const grid = container.querySelector<HTMLElement>('[style*="grid-template-columns"]')!
  expect(grid.style.width).toBe('100%')
  expect(grid.style.gridTemplateColumns).toBe('minmax(220px, 2fr) minmax(160px, 1fr) 132px')
  expect(screen.queryByText('Scroll horizontally for more')).toBeNull()
})

it('keeps the empty message and recovery action outside the wide table, separate from loading', () => {
  vi.stubGlobal('ResizeObserver', class { observe() {} disconnect() {} })
  const props = { columns: [{ id: 'name', header: 'Name' }], data: [], enableColumnPersistence: false }
  const { container, rerender } = render(<ResponsiveTable {...props} isLoading loadingState="Loading records" />)
  expect(screen.getByText('Loading records')).toBeTruthy()
  expect(container.querySelector('[data-slot="list-empty"]')).toBeNull()
  rerender(<ResponsiveTable {...props} emptyMessage="No matching names." />)
  expect(screen.getByText('No matching names').closest('[data-slot="list-empty"]')).toBeTruthy()
  expect(container.querySelector('[style*="min-width: 1600px"]')).toBeNull()
  const clear = vi.fn()
  rerender(<ResponsiveTable {...props} emptyMessage={<button onClick={clear}>Clear filters</button>} />)
  fireEvent.click(screen.getByRole('button', { name: 'Clear filters' }))
  expect(clear).toHaveBeenCalledOnce()
})
