import type { HostingMap } from './map-model'

type Box = Pick<DOMRect, 'left' | 'right' | 'width' | 'top' | 'bottom'>
type Point = [number, number]

function roundedPath(points: Point[]) {
  const path = [`M${points[0]}`]
  for (let i = 1; i < points.length - 1; i++) {
    const [x, y] = points[i]
    const [ax, ay] = points[i - 1]
    const [bx, by] = points[i + 1]
    const radius = Math.min(9, Math.hypot(ax - x, ay - y) / 2, Math.hypot(bx - x, by - y) / 2)
    path.push(`L${x + Math.sign(ax - x) * radius},${y + Math.sign(ay - y) * radius}`)
    path.push(`Q${x},${y} ${x + Math.sign(bx - x) * radius},${y + Math.sign(by - y) * radius}`)
  }
  return path.join(' ') + ' L' + points.at(-1)
}

// In a wrapped grid, exit each inner row through its gutter. Only cross
// columns in the clear space between the app grid and the data grid.
export function connections(map: Pick<HostingMap, 'cards' | 'databases'>, apps: Box[], data: Box[], gap: number) {
  const upper = Math.max(...apps.map((box) => box.bottom))
  const lower = data[0]?.top
  const edges = map.cards.flatMap((app, source) => 'sandbox' in app ? [] : app.databases.map((db) => {
    const same = app.databases.filter((item) => item.kind === db.kind)
    const port = same.length > 1 ? (same.indexOf(db) + 1) / (same.length + 1)
      : db.kind === 'postgres' ? 0.28 : 0.5
    return { source, target: map.databases.indexOf(db), port, kind: db.kind }
  }))
  return edges.map(({ source, target, port, kind }) => {
    const from = apps[source]
    const to = data[target]
    const peers = edges.filter((edge) => edge.target === target)
    const slot = (peers.findIndex((edge) => edge.source === source) + 1) / (peers.length + 1)
    const start: Point = [from.left + from.width * port, from.bottom]
    const aligned = peers.length === 1 && start[0] > to.left + 16 && start[0] < to.right - 16
    const end: Point = [aligned ? start[0] : to.left + to.width * slot, to.top]
    const lane = upper + (lower - upper) * (kind === 'postgres' ? 0.3 : 0.5) + peers.length
    const points: Point[] = [start]
    let x1 = start[0]
    let x2 = end[0]
    if (from.bottom < upper - 1) {
      x1 = start[0] < end[0] ? from.right + gap : from.left - gap
      points.push([start[0], from.bottom + gap], [x1, from.bottom + gap])
    }
    if (to.top > lower + 1) x2 = start[0] < end[0] ? to.left - gap : to.right + gap
    if (Math.abs(x1 - x2) >= 3) points.push([x1, lane], [x2, lane])
    if (x2 !== end[0]) points.push([x2, to.top - gap], [end[0], to.top - gap])
    points.push(end)
    return { source, target, start, end, path: roundedPath(points) }
  })
}
