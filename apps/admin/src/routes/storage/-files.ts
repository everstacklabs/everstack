import type { StorageObject } from '@/server/storage'

export function formatBytes(bytes: bigint) {
    if (bytes <= 0n) return '0 B'
    const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB', 'EB']
    const value = Number(bytes)
    const unit = Math.min(Math.floor(Math.log(value) / Math.log(1024)), units.length - 1)
    return Number((value / 1024 ** unit).toFixed(1)) + ' ' + units[unit]
}

export function visibleKey(key: string) {
    return key.replace(/^tenants\/[^/]+\//, '')
}

// Offset-based pages can overlap when a new upload arrives between requests.
export function uniqueFiles(pages: { objects: StorageObject[] }[]) {
    return [...new Map(pages.flatMap((page) => page.objects.map((file) => [file.id, file] as const))).values()]
}

export function byPurpose(files: StorageObject[]) {
    const groups = new Map<number, { count: number; bytes: bigint }>()
    for (const file of files) {
        const group = groups.get(file.purpose) ?? { count: 0, bytes: 0n }
        group.count++
        group.bytes += file.sizeBytes
        groups.set(file.purpose, group)
    }
    return [...groups.entries()].sort((a, b) => Number(b[1].bytes - a[1].bytes))
}

type Entry =
    | { kind: 'folder'; id: string; name: string; count: number; bytes: bigint; configId: string }
    | { kind: 'file'; id: string; name: string; file: StorageObject; configId: string }

export function storageEntries(files: StorageObject[], configId: string, path: string[], search: string): Entry[] {
    const prefix = path.length ? path.join('/') + '/' : ''
    const needle = search.trim().toLowerCase()
    const folders = new Map<string, Extract<Entry, { kind: 'folder' }>>()
    const matches: Entry[] = []
    for (const file of files) {
        if (configId && file.configId !== configId) continue
        const key = visibleKey(file.key)
        if (!key.startsWith(prefix)) continue
        const rest = key.slice(prefix.length)
        if (!rest) continue
        const slash = rest.indexOf('/')
        if (!needle && slash >= 0) {
            const name = rest.slice(0, slash)
            const id = JSON.stringify([file.configId, name])
            const folder = folders.get(id) ?? { kind: 'folder', id, name, configId: file.configId, count: 0, bytes: 0n }
            folder.count++
            folder.bytes += file.sizeBytes
            folders.set(id, folder)
        } else if (!needle || rest.toLowerCase().includes(needle) || file.filename.toLowerCase().includes(needle)) {
            matches.push({ kind: 'file', id: file.id, name: file.filename || rest, configId: file.configId, file })
        }
    }
    const order = (a: Entry, b: Entry) => a.name.localeCompare(b.name)
    return [...[...folders.values()].sort(order), ...matches.sort(order)]
}
