import { expect, it } from 'vitest'
import type { StorageObject } from '@/server/storage'
import { byPurpose, formatBytes, storageEntries, uniqueFiles, visibleKey } from './-files'

const file = (id: string, configId: string, name: string) =>
    ({
        id,
        configId,
        key: 'tenants/workspace/datasets/' + name,
        filename: name,
        sizeBytes: 512n,
        purpose: 1,
    }) as StorageObject
const a = file('1', 'a', 'red.csv')
const b = file('2', 'b', 'blue.csv')
const c = file('3', 'a', 'green.csv')

it('keeps identically named folders in separate buckets and opens only the selected one', () => {
    expect(storageEntries([a, b, c], '', [], '')).toMatchObject([
        { kind: 'folder', configId: 'a', count: 2, bytes: 1024n },
        { kind: 'folder', configId: 'b', count: 1, bytes: 512n },
    ])
    expect(storageEntries([a, b, c], 'a', ['datasets'], '').map((entry) => entry.name)).toEqual([
        'green.csv',
        'red.csv',
    ])
    expect(storageEntries([a, b, c], 'a', [], 'BLUE')).toEqual([])
    expect(storageEntries([a, b, c], '', [], 'BLUE')).toMatchObject([{ kind: 'file', id: '2' }])
    expect(visibleKey(a.key)).toBe('datasets/red.csv')
})
it('counts each file once across overlapping pages and retains zero byte files', () => {
    const files = uniqueFiles([{ objects: [a, b] }, { objects: [b, { ...c, sizeBytes: 0n, purpose: 5 }] }])
    expect(byPurpose(files)).toEqual([
        [1, { count: 2, bytes: 1024n }],
        [5, { count: 1, bytes: 0n }],
    ])
    expect(formatBytes(1024n)).toBe('1 KB')
    expect(formatBytes(0n)).toBe('0 B')
})
