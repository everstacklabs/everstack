import { describe, expect, it } from 'vitest'
import { shellRows, shellsReducer, type Shells } from './shell-set'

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
