// @vitest-environment jsdom

import { act, renderHook } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { useSandboxShell } from './use-sandbox'

vi.mock('@/server/sandbox', () => ({}))
vi.mock('@/hooks/auth/use-auth', () => ({}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'http://localhost' }))

afterEach(() => vi.unstubAllGlobals())

it('preserves split UTF-8 shell output across binary frames and heartbeat replies', () => {
  const socket = { onmessage: (_event: MessageEvent) => {}, close: vi.fn() }
  vi.stubGlobal('WebSocket', vi.fn(function () { return socket }))
  const output: string[] = []
  const { result, unmount } = renderHook(() => useSandboxShell('sandbox'))
  act(() => result.current.connect((text) => output.push(text)))
  const bytes = new TextEncoder().encode('❯ 🚀')
  act(() => {
    for (const byte of bytes) {
      socket.onmessage(new MessageEvent('message', { data: Uint8Array.of(byte).buffer }))
      socket.onmessage(new MessageEvent('message', { data: '{"type":"pong"}' }))
    }
  })
  unmount()
  expect(output.join('')).toBe('❯ 🚀')
})
