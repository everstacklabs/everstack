import { expect, it } from 'vitest'
import type { AppDatabase } from '@/server/app-services'
import { connections } from './connections'
import type { SandboxInstance } from '@/server/sandbox'
import type { AppNode } from './map-model'

const rect = (left: number, top: number, width = 180, height = 120) =>
  ({ left, right: left + width, width, top, bottom: top + height })
const db = (id: string): AppDatabase => ({ id, name: id, kind: 'redis', linked_apps: [], status: 'ready' })
const app = (id: string, databases: AppDatabase[]): AppNode => ({ id, name: id, status: 'Live', worker: false, databases })

it('separates endpoints for shared databases and an app with two links after resize', () => {
  const databases = [db('a'), db('b')]
  const map = { cards: [app('one', databases), app('two', [databases[0]])], databases }
  for (const width of [180, 300]) {
    const top = [rect(0, 0, width), rect(width + 20, 0, width)]
    const bottom = [rect(0, 200, width), rect(width + 20, 200, width)]
    const result = connections(map, top, bottom, 10)
    expect(result.map(({ source, target }) => [source, target])).toEqual([[0, 0], [0, 1], [1, 0]])
    expect(result[0].start).not.toEqual(result[1].start)
    expect(result[0].end).not.toEqual(result[2].end)
    expect(result[0].start[0]).toBeCloseTo(width / 3)
    expect(result[1].end).toEqual([width + 20 + width / 2, 200])
  }
})

it('routes through the gap around intermediate rows', () => {
  const databases = [db('a'), db('b'), db('c')]
  const apps = [app('x', [databases[2]]), app('y', []), app('z', [])]
  const [line] = connections({ cards: apps, databases },
    [rect(0, 0), rect(200, 0), rect(0, 140)],
    [rect(0, 340), rect(200, 340), rect(0, 480)], 10)
  expect(line.start).toEqual([90, 120])
  expect(line.end).toEqual([90, 480])
  expect(line.path).toContain('-10,')
  expect(line.path).toContain('190,')
  expect(line.path).not.toMatch(/NaN|undefined/)
})

it('anchors a finished app in its inventory slot while its neighbour is loading', () => {
  const databases = [db('one')]
  const sandbox: SandboxInstance = {
    id: 'loading', status: 'running', sessionId: '', tenantId: '', backend: 'docker',
    containerId: '', image: '', createdAt: '', expiresAt: '',
  }
  const cards = [{ sandbox, app: null, pending: true }, app('linked', databases)]
  const [line] = connections({ cards, databases }, [rect(0, 0), rect(200, 0)], [rect(0, 200)], 10)
  expect(line.source).toBe(1)
  expect(line.start).toEqual([290, 120])
})
