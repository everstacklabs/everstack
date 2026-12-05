// @vitest-environment jsdom
import { beforeEach, describe, expect, it } from 'vitest'
import { pageMemoryOf, readPageMemory, restoredSearch, searchNamesAny, writePageMemory } from './page-memory'

function memoryStorage(): Storage {
  const data = new Map<string, string>()
  return {
    get length() {
      return data.size
    },
    clear: () => data.clear(),
    getItem: (k) => data.get(k) ?? null,
    key: (i) => [...data.keys()][i] ?? null,
    removeItem: (k) => void data.delete(k),
    setItem: (k, v) => void data.set(k, String(v)),
  }
}

const KEYS = ['tab', 'range', 'agent'] as const

describe('page memory', () => {
  beforeEach(() => {
    // The runner's Node exposes a non-functional localStorage; use a real one.
    Object.defineProperty(window, 'localStorage', { value: memoryStorage(), configurable: true })
  })

  it('keeps the named strings and never a custom range', () => {
    expect(pageMemoryOf({ tab: 'trends', range: '7d', agent: 'a1', q: 'x' }, KEYS)).toEqual({
      tab: 'trends',
      range: '7d',
      agent: 'a1',
    })
    expect(pageMemoryOf({ tab: 'trends', range: 'custom', from: 'a', to: 'b' }, [...KEYS, 'from', 'to'])).toEqual({
      tab: 'trends',
    })
  })

  it('sees which keys a raw search names', () => {
    expect(searchNamesAny('?tab=history', KEYS)).toBe(true)
    expect(searchNamesAny('?q=foo', KEYS)).toBe(false)
    expect(searchNamesAny('', KEYS)).toBe(false)
  })

  it('restores over the URL only when the URL names none of the keys', () => {
    writePageMemory('outcomes', { tab: 'trends', range: '7d' })
    expect(restoredSearch('outcomes', KEYS, { searchStr: '', search: {} })).toEqual({ tab: 'trends', range: '7d' })
    expect(restoredSearch('outcomes', KEYS, { searchStr: '?score=x', search: { score: 'x' } })).toEqual({
      score: 'x',
      tab: 'trends',
      range: '7d',
    })
    // The URL wins outright.
    expect(restoredSearch('outcomes', KEYS, { searchStr: '?tab=overview', search: { tab: 'overview' } })).toBeNull()
  })

  it('drops memory the route no longer accepts', () => {
    writePageMemory('metrics', { tab: 'gone' })
    expect(restoredSearch('metrics', KEYS, { searchStr: '', search: {} }, (s) => s.tab !== 'gone')).toBeNull()
  })

  it('survives broken or missing storage', () => {
    window.localStorage.setItem('everstack.page-memory.x', '{not json')
    expect(readPageMemory('x')).toEqual({})
    Object.defineProperty(window, 'localStorage', {
      configurable: true,
      get() {
        throw new Error('denied')
      },
    })
    expect(readPageMemory('x')).toEqual({})
    expect(() => writePageMemory('x', { tab: 'a' })).not.toThrow()
  })
})
