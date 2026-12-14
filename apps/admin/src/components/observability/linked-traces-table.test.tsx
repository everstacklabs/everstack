import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it, vi } from 'vitest'
import { LinkedTracesTable } from './linked-traces-table'

vi.mock('@tanstack/react-router', () => ({ useNavigate: () => vi.fn() }))
vi.mock('@tanstack/react-query', () => ({
  useQuery: () => ({
    data: { traces: [
      { totalCost: 0, unpricedSpanCount: 1 },
      { totalCost: 0, pricedSpanCount: 1 },
      { totalCost: 0.00000025, pricedSpanCount: 1, unpricedSpanCount: 1 },
      { totalCost: 0.012 },
      { totalCost: 0 },
    ] },
  }),
}))
vi.mock('@/server/traces', () => ({ listRichTraces: vi.fn() }))
vi.mock('@/components/layout/shell/list-error', () => ({ ListError: vi.fn() }))
vi.mock('@/components/layout/shell/list-empty', () => ({ ListEmpty: vi.fn() }))
vi.mock('@everstack/ui/rows', () => ({ SkelRows: vi.fn() }))
vi.mock('@/ui/table', () => ({
  ResponsiveTable({ columns, data }: {
    columns: { id: string, render: (trace: unknown) => React.ReactNode }[]
    data: unknown[]
  }) {
    const cell = columns.find((c) => c.id === 'cost')!
    return <div>{data.map((row, i) => <p key={i}>{cell.render(row)}</p>)}</div>
  },
}))

it('shows measured zero, partial, unpriced and legacy trace costs in linked rows', () => {
  const markup = renderToStaticMarkup(<LinkedTracesTable sessionId="session" />)
  expect(markup).toContain('Unpriced')
  expect(markup).toContain('$0.00000')
  expect(markup).toContain('&lt;$0.00001 (partial)')
  expect(markup).toContain('$0.01200')
  expect(markup).toContain('Unavailable')
})
