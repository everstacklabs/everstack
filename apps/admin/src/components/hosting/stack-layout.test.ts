import { expect, it } from 'vitest'
import type { AppDatabase } from '@/server/app-services'
import type { AppNode } from './map-model'
import { platePosition, stackLayout } from './stack-layout'

function apps(count: number): AppNode[] {
  return Array.from({ length: count }, (_, index) => ({
    id: String(index), name: 'App ' + index, status: 'Live', worker: false, databases: [],
  }))
}
function store(id: string, ...users: number[]): AppDatabase {
  return { id, name: id, kind: 'postgres', status: 'ready', linked_apps: users.map(String) }
}

it('moves sharers together, pads the short column and keeps independent stores on the shelf', () => {
  const input = apps(3)
  const unused = store('unused')
  const { rows, loose } = stackLayout(input, [store('both', 0, 2), store('own', 0), unused], 4)
  expect(loose).toEqual([unused])
  expect(input.map((app) => app.id)).toEqual(['0', '1', '2'])
  const [row] = rows
  const first = row.apps.findIndex(({ id }) => id === '0')
  const other = row.apps.findIndex(({ id }) => id === '2')
  expect(Math.abs(first - other)).toBe(1)
  expect(row.plates).toMatchObject([
    { kind: 'store', col: first + 1, row: 3, width: 1, database: { id: 'own' } },
    { kind: 'spacer', col: other + 1, row: 3, width: 1 },
    { kind: 'store', col: Math.min(first, other) + 1, row: 4, width: 2, database: { id: 'both' } },
  ])
  expect(platePosition(row.plates[2], row.next)).toMatchObject({
    gridRow: '4 / span 1', borderBottomLeftRadius: 11, borderBottomRightRadius: 11,
  })
  expect(platePosition(row.plates[0], row.next, true).gridRow).toBe('2 / span 1')
})

it('uses the full dock on the first app and a reference when a store crosses rows', () => {
  const input = apps(9)
  const { rows } = stackLayout(input, [store('all', 0, 1, 2, 3, 4), store('far', 0, 8)], 4)
  expect(rows.flatMap(({ apps }) => apps)).toEqual(input)
  expect(rows.map(({ apps }) => apps.length)).toEqual([4, 4, 1])
  const plates = rows.flatMap((row) => row.plates)
  expect(plates.filter((item) => item.kind === 'store')).toHaveLength(2)
  expect(plates.filter((item) => item.kind === 'reference')).toHaveLength(5)
  expect(rows[2].plates[0]).toMatchObject({ kind: 'reference', col: 1, database: { id: 'far' } })
})

it('keeps the desktop stack order when shared stores repeat on the phone', () => {
  const input = apps(7)
  const stores = [store('orders', 0, 2, 4), store('sessions', 0, 1), store('help', 1, 6)]
  const desktop = stackLayout(input, stores, 4).rows.flatMap((row) => row.apps)
  const phone = stackLayout(input, stores, 1).rows
  expect(desktop).not.toEqual(input)
  expect(phone.map((row) => row.apps[0])).toEqual(desktop)
  expect(phone[0].plates.map((plate) => plate.kind)).toEqual(['store', 'store'])
})

it('lists the shared store in every single-column stack without phantom users', () => {
  const { rows } = stackLayout(apps(2), [store('shared', 0, 0, 1, 99)], 1)
  expect(rows).toHaveLength(2)
  for (const row of rows) {
    expect(row.plates).toMatchObject([{ kind: 'store', users: [{ id: '0' }, { id: '1' }], col: 1 }])
  }
})

it('never overlaps a cell or spans a non-user when shared groups cannot all be adjacent', () => {
  const { rows } = stackLayout(apps(5), [store('a', 0, 1), store('b', 0, 2),
    store('c', 0, 3), store('d', 2, 4), store('e', 0, 1, 2), store('single', 1)], 4)
  expect(rows.some((row) => row.plates.some((cell) => cell.kind === 'reference'))).toBe(true)
  for (const row of rows) {
    const occupied = new Set<string>()
    row.plates.forEach((cell) => {
      for (let col = cell.col; col < cell.col + cell.width; col++) {
        if (cell.kind !== 'spacer') expect(cell.users).toContain(row.apps[col - 1])
        for (let line = cell.row; line < cell.row + cell.height; line++) {
          const key = col + '/' + line
          expect(occupied.has(key)).toBe(false)
          occupied.add(key)
        }
      }
    })
    expect(occupied.size).toBe(row.next.reduce((total, line) => total + line - 3, 0))
  }
})
