import { describe, expect, it } from 'vitest'
import { getNodeHandles, pruneEdgesForNodeHandles, getDefaultConfig, previewNodeConfig, NODE_REGISTRY } from './node-registry'

const sourceIds = (type: Parameters<typeof getNodeHandles>[0], config?: unknown) =>
  getNodeHandles(type, config)
    .filter((h) => h.type === 'source')
    .map((h) => h.id)

describe('getNodeHandles', () => {
  it('uses Out for state get/set and Changed/Unchanged for detect_change', () => {
    expect(sourceIds('state', { operation: 'get' })).toEqual(['out'])
    expect(sourceIds('state', { operation: 'set' })).toEqual(['out'])
    expect(sourceIds('state', undefined)).toEqual(['out'])
    expect(sourceIds('state', { operation: 'detect_change' })).toEqual(['changed', 'unchanged'])
  })

  it('returns registry handles for other types', () => {
    expect(getNodeHandles('ifElse', {})).toBe(NODE_REGISTRY.ifElse.handles)
    expect(sourceIds('notify', getDefaultConfig('notify'))).toEqual(['out'])
  })
})

describe('pruneEdgesForNodeHandles', () => {
  const edges = [
    { id: 'e1', source: 's', sourceHandle: 'changed', target: 'a' },
    { id: 'e2', source: 's', sourceHandle: 'unchanged', target: 'b' },
    { id: 'e3', source: 's', sourceHandle: null, target: 'c' },
    { id: 'e4', source: 'other', sourceHandle: 'changed', target: 'd' },
  ]

  it('drops edges on handles the state node no longer has', () => {
    const next = pruneEdgesForNodeHandles(edges, 's', 'state', { operation: 'get' })
    expect(next.map((e) => e.id)).toEqual(['e3', 'e4'])
  })

  it('keeps edges when the handles still exist', () => {
    expect(pruneEdgesForNodeHandles(edges, 's', 'state', { operation: 'detect_change' })).toBe(edges)
  })

  it('never touches non-state nodes', () => {
    expect(pruneEdgesForNodeHandles(edges, 's', 'ifElse', {})).toBe(edges)
  })
})

describe('previewNodeConfig', () => {
  it('infers detect_change from branch edges, either key style', () => {
    expect(previewNodeConfig('state', 's', [{ source: 's', sourceHandle: 'changed' }]).operation).toBe('detect_change')
    expect(previewNodeConfig('state', 's', [{ source: 's', source_handle: 'unchanged' }]).operation).toBe('detect_change')
  })

  it('keeps defaults otherwise', () => {
    expect(previewNodeConfig('state', 's', [{ source: 's', sourceHandle: 'out' }]).operation).toBe('get')
    expect(previewNodeConfig('state', 's', [{ source: 'x', sourceHandle: 'changed' }]).operation).toBe('get')
    expect(previewNodeConfig('notify', 's', [])).toEqual(getDefaultConfig('notify'))
  })
})
