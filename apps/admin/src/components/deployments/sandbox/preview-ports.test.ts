import { describe, expect, it } from 'vitest'
import { canSuggestPreviewPort, comparePreviewPorts, isLocalPreviewPort } from './ports-tab'

describe('sandbox preview ports', () => {
  it('ranks common app ports first and uses numeric order within each group', () => {
    const ports = [9000, 41653, 8999, 80, 5173, 3999, 3000, 4173, 5000, 32767, 32768]
    expect(ports.sort(comparePreviewPorts)).toEqual([3000, 3999, 4173, 5000, 5173, 8999, 80, 9000, 32767, 32768, 41653])
  })

  it('excludes ephemeral ports from automatic suggestions', () => {
    expect([0, 32768, 41653].find(canSuggestPreviewPort)).toBeUndefined()
    expect(canSuggestPreviewPort(32767)).toBe(true)
  })

  it('shows the localhost hint only when every TCP listener for the port is local', () => {
    const local = { port: 3000, protocol: 'tcp6', address: '::1', pid: 1, process: 'vite', isExposed: false }
    const guest = { ...local, address: '0.0.0.0' }
    expect(isLocalPreviewPort([local, { ...guest, protocol: 'udp' }], 3000)).toBe(true)
    expect(isLocalPreviewPort([local, guest], 3000)).toBe(false)
    expect(isLocalPreviewPort([local], 8080)).toBe(false)
  })
})
