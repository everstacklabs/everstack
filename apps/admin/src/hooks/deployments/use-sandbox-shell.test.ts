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

// A socket the test drives: open it, send it frames, close it.
type FakeSocket = {
  onopen: () => void
  onmessage: (event: MessageEvent) => void
  onclose: (event: CloseEvent) => void
  onerror: () => void
  close: ReturnType<typeof vi.fn>
  send: ReturnType<typeof vi.fn>
  readyState: number
}

function fakeSockets() {
  const sockets: FakeSocket[] = []
  const ctor = vi.fn(function () {
    const socket: FakeSocket = {
      onopen: () => {}, onmessage: () => {}, onclose: () => {}, onerror: () => {},
      close: vi.fn(), send: vi.fn(), readyState: 1,
    }
    sockets.push(socket)
    return socket
  })
  vi.stubGlobal('WebSocket', Object.assign(ctor, { OPEN: 1 }))
  return sockets
}

const attached = (socket: FakeSocket) => {
  socket.onopen()
  socket.onmessage(new MessageEvent('message', { data: JSON.stringify({ type: 'session', session_id: 'shell-a' }) }))
}

it('says a pinned shell ended when it exits, and does not reconnect to a new one under the same id', () => {
  vi.useFakeTimers()
  const sockets = fakeSockets()
  const onShellEnded = vi.fn()
  const { result, unmount } = renderHook(() => useSandboxShell('sandbox', { shellSessionId: 'shell-a', onShellEnded }))
  act(() => result.current.connect(() => {}))
  act(() => attached(sockets[0]!))
  expect(result.current.isConnected).toBe(true)
  act(() => sockets[0]!.onclose(new CloseEvent('close', { code: 1000, reason: 'shell exited' })))
  act(() => { vi.advanceTimersByTime(10_000) })
  expect(result.current.isSessionEnded).toBe(true)
  expect(result.current.isReconnecting).toBe(false)
  expect(sockets).toHaveLength(1)
  // The terminal shows the ended state; letting go is the page's call.
  expect(onShellEnded).not.toHaveBeenCalled()
  unmount()
  vi.useRealTimers()
})

it('treats session_gone after the shell was attached as ended', () => {
  vi.useFakeTimers()
  const sockets = fakeSockets()
  const onShellEnded = vi.fn()
  const { result, unmount } = renderHook(() => useSandboxShell('sandbox', { shellSessionId: 'shell-a', onShellEnded }))
  act(() => result.current.connect(() => {}))
  act(() => attached(sockets[0]!))
  // The network drops; the reconnect finds the shell gone.
  act(() => sockets[0]!.onclose(new CloseEvent('close', { code: 1006 })))
  act(() => { vi.advanceTimersByTime(1_000) })
  expect(sockets).toHaveLength(2)
  act(() => {
    sockets[1]!.onopen()
    sockets[1]!.onmessage(new MessageEvent('message', { data: JSON.stringify({ type: 'session_gone' }) }))
    sockets[1]!.onclose(new CloseEvent('close', { code: 1000, reason: 'session_gone' }))
  })
  act(() => { vi.advanceTimersByTime(10_000) })
  expect(result.current.isSessionEnded).toBe(true)
  expect(sockets).toHaveLength(2)
  expect(onShellEnded).not.toHaveBeenCalled()
  unmount()
  vi.useRealTimers()
})

it('still hands a stale id nobody saw back to the page, as before', () => {
  vi.useFakeTimers()
  const sockets = fakeSockets()
  const onShellEnded = vi.fn()
  const { result, unmount } = renderHook(() => useSandboxShell('sandbox', { shellSessionId: 'stale', onShellEnded }))
  act(() => result.current.connect(() => {}))
  act(() => {
    sockets[0]!.onopen()
    sockets[0]!.onmessage(new MessageEvent('message', { data: JSON.stringify({ type: 'session_gone' }) }))
  })
  expect(onShellEnded).toHaveBeenCalledTimes(1)
  expect(result.current.isSessionEnded).toBe(false)
  unmount()
  vi.useRealTimers()
})

it('does not reset the retry count for a socket that opens and drops straight away', () => {
  vi.useFakeTimers()
  const sockets = fakeSockets()
  const { result, unmount } = renderHook(() => useSandboxShell('sandbox', { shellSessionId: 'shell-a' }))
  act(() => result.current.connect(() => {}))
  for (let i = 0; i < 3; i++) {
    act(() => {
      sockets[i]!.onopen()
      sockets[i]!.onclose(new CloseEvent('close', { code: 1006 }))
    })
    act(() => { vi.advanceTimersByTime(5_000) })
  }
  expect(result.current.reconnectAttempt).toBe(3)
  // A shell that stays up resets it.
  act(() => attached(sockets[3]!))
  expect(result.current.reconnectAttempt).toBe(0)
  unmount()
  vi.useRealTimers()
})
