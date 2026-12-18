import { describe, expect, it } from 'vitest'
import { closeFallback, nextShell, shellRows, shellsReducer, type Shells } from './shell-set'

const one: Shells = { open: ['a'], activeId: 'a', unread: [] }

describe('the shells a tab holds open', () => {
  it('counts a new shell at once and puts it on screen', () => {
    const next = shellsReducer(one, { type: 'show', id: 'b' })
    expect(next.open).toEqual(['a', 'b'])
    expect(next.activeId).toBe('b')
  })

  it('switching to a shell already open here does not open it twice', () => {
    const two = shellsReducer(one, { type: 'show', id: 'b' })
    expect(shellsReducer(two, { type: 'show', id: 'a' })).toEqual({ open: ['a', 'b'], activeId: 'a', unread: [] })
  })

  it('marks output from a background shell as unread until it is shown', () => {
    const two = shellsReducer(one, { type: 'show', id: 'b' })
    const noisy = shellsReducer(two, { type: 'output', id: 'a' })
    expect(noisy.unread).toEqual(['a'])
    expect(shellsReducer(noisy, { type: 'output', id: 'b' }).unread).toEqual(['a'])
    expect(shellsReducer(noisy, { type: 'show', id: 'a' }).unread).toEqual([])
  })

  it('drops a closed shell and moves to another one open here', () => {
    const two = shellsReducer(one, { type: 'show', id: 'b' })
    expect(shellsReducer(two, { type: 'close', id: 'b', fallback: 'z' })).toEqual({ open: ['a'], activeId: 'a', unread: [] })
  })

  it('never leaves the console without a shell', () => {
    expect(shellsReducer(one, { type: 'close', id: 'a', fallback: 'z' })).toEqual({ open: ['z'], activeId: 'z', unread: [] })
  })
})

describe('the rows the rail shows', () => {
  const listed = { id: 'srv', attached_clients: 0, idle_seconds: 240, created_unix: 1 }

  it('lists what the sandbox reports, then shells only this tab knows about', () => {
    expect(shellRows([listed], ['tab-1', 'srv', 'tab-2']).map((row) => row.id)).toEqual(['srv', 'tab-1', 'tab-2'])
  })

  it('shows a shell once when the sandbox reports one this tab opened', () => {
    expect(shellRows([listed], ['srv'])).toEqual([listed])
  })

  it('counts every shell this tab opened when the sandbox reports none', () => {
    expect(shellRows([], ['a', 'b', 'c'])).toHaveLength(3)
  })
})

describe('the shell offered when one ends', () => {
  const row = (id: string) => ({ id, attached_clients: 0, idle_seconds: 0, created_unix: 1 })

  it('numbers the ended shell and the offered one as the rail does, once the sandbox stops listing it', () => {
    // Shell 1 of three ended; the sandbox lists only the other two now, and
    // this tab still holds the ended one open, so the rail shows it last.
    const rows = shellRows([row('b'), row('c')], ['a', 'b'])
    expect(rows.map((r) => r.id)).toEqual(['b', 'c', 'a'])
    expect(rows.findIndex((r) => r.id === 'a') + 1).toBe(3)
    expect(nextShell(rows, 'a')).toEqual({ id: 'b', ordinal: 1 })
  })

  it('offers nothing when no other shell is left', () => {
    expect(nextShell(shellRows([], ['a']), 'a')).toBeUndefined()
  })
})

describe('closeFallback', () => {
  const row = (id: string, attached_clients: number) => ({ id, attached_clients, idle_seconds: 0, created_unix: 1 })

  it('falls back to a shell nobody is attached to', () => {
    expect(closeFallback([row('ssh', 1), row('idle', 0)], 'closing')).toBe('idle')
  })

  it('never takes over a shell in use elsewhere, or the one closing', () => {
    const id = closeFallback([row('closing', 0), row('ssh', 1)], 'closing')
    expect(id).not.toBe('ssh')
    expect(id).not.toBe('closing')
    expect(id).toMatch(/\S/)
  })
})
