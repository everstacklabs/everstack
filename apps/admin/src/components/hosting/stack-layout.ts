import type { AppDatabase } from '@/server/app-services'
import type { SiteComponent } from '@/server/hosting-products'
import type { AppNode } from './map-model'

export const STACK_COLUMNS = 4

// Coordinates are one-based CSS grid lines. Titles and cards occupy rows 1 and 2.
type Cell = { col: number; row: number; width: number; height: number }
type Plate = Cell & (
  | { kind: 'spacer' }
  | { kind: 'store' | 'reference'; database: AppDatabase; users: AppNode[] }
)

function adjacent(users: number[], positions: number[], columns: number) {
  let first = Infinity
  let last = -1
  for (const index of users) {
    first = Math.min(first, positions[index])
    last = Math.max(last, positions[index])
  }
  return last - first + 1 === users.length && Math.floor(first / columns) === Math.floor(last / columns)
}

// Prefer spans that cover more users. Break ties by moving as few columns as
// possible. Never run a factorial search on an unbounded gateway response.
function arrange(count: number, columns: number, groups: number[][]) {
  const order = Array.from({ length: count }, (_, i) => i)
  const shared = groups.filter((group) => group.length > 1 && group.length <= columns)
  if (count > 8 || shared.every((group) => adjacent(group, order, columns))) return order
  const positions: number[] = []
  let best = order
  let score = -Infinity
  function visit(start: number, distance: number) {
    if (start === count) {
      let value = -distance
      for (const group of shared) {
        if (adjacent(group, positions, columns)) value += 100 * group.length
      }
      if (value > score) {
        score = value
        best = order.slice()
      }
      return
    }
    for (let i = start; i < count; i++) {
      const id = order[i]
      positions[id] = start
      order[i] = order[start]
      order[start] = id
      visit(start + 1, distance + Math.abs(id - start))
      order[start] = order[i]
      order[i] = id
    }
  }
  visit(0, 0)
  return best
}

export function stackLayout(apps: AppNode[], databases: AppDatabase[], columns: number, sites: SiteComponent[] = []) {
  const groups = databases.map((db) => {
    const linked = new Set(db.linked_apps)
    return apps.flatMap((app, index) => linked.has(app.id) ? [index] : [])
  })
  // Phone rows repeat shared stores but follow the same app order as the map.
  const order = arrange(apps.length, columns === 1 ? STACK_COLUMNS : columns, groups)
  const positions: number[] = []
  order.forEach((index, position) => { positions[index] = position })
  // Independent services fill the last row after arranging the app users.
  // They never participate in database placement, even when IDs overlap.
  const rows: { apps: AppNode[]; sites: SiteComponent[]; next: number[]; plates: Plate[] }[] = []
  for (let i = 0; i < order.length + sites.length; i += columns) {
    const items = order.slice(i, i + columns).map((index) => apps[index])
    const offset = Math.max(0, i - order.length)
    rows.push({ apps: items, sites: sites.slice(offset, offset + columns - items.length), next: items.map(() => 3), plates: [] })
  }
  const loose: AppDatabase[] = []
  const spans: { database: AppDatabase; users: number[] }[] = []
  databases.forEach((database, index) => {
    const users = groups[index].sort((a, b) => positions[a] - positions[b])
    if (!users.length) {
      loose.push(database)
    } else if (users.length > 1 && adjacent(users, positions, columns)) {
      spans.push({ database, users })
    } else {
      users.forEach((id, i) => {
        const position = positions[id]
        const row = rows[Math.floor(position / columns)]
        const col = position % columns
        row.plates.push({
          kind: i && columns > 1 ? 'reference' : 'store', database, users: users.map((u) => apps[u]),
          col: col + 1, row: row.next[col]++, width: 1, height: 1,
        })
      })
    }
  })
  // Dock shared stores below private ones, filling only the columns they span.
  spans.sort((a, b) => a.users.length - b.users.length).forEach(({ database, users }) => {
    const first = positions[users[0]]
    const row = rows[Math.floor(first / columns)]
    const start = first % columns
    const end = start + users.length
    const line = Math.max(...row.next.slice(start, end))
    for (let i = start; i < end; i++) {
      const height = line - row.next[i]
      if (height) row.plates.push({ kind: 'spacer', col: i + 1, row: row.next[i], width: 1, height })
      row.next[i] = line + 1
    }
    row.plates.push({
      kind: 'store', database, users: users.map((u) => apps[u]),
      col: start + 1, row: line, width: users.length, height: 1,
    })
  })
  return { rows, loose }
}

export type StackRow = ReturnType<typeof stackLayout>['rows'][number]
export type StackPlate = Exclude<Plate, { kind: 'spacer' }>

export function platePosition(cell: Cell, next: number[], mini = false) {
  const bottom = cell.row + cell.height
  const radius = mini ? 6 : 11
  return {
    gridColumn: cell.col + ' / span ' + cell.width,
    gridRow: (cell.row - Number(mini)) + ' / span ' + cell.height,
    borderBottomLeftRadius: bottom === next[cell.col - 1] ? radius : 0,
    borderBottomRightRadius: bottom === next[cell.col + cell.width - 2] ? radius : 0,
  }
}
