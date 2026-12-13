// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { DesktopPanel, desktopEnabled } from './desktop-panel'
import type { SandboxInstance } from '@/server/sandbox'

const { rpc } = vi.hoisted(() => ({ rpc: vi.fn() }))
vi.mock('@/server/sandbox', () => ({ sandboxRPC: rpc }))
vi.mock('./console-panel', () => ({
  CONSOLE_SECONDARY: '',
  ConsolePanelHeader: ({ children }: { children: React.ReactNode }) => <header>{children}</header>,
}))

const calls = () => rpc.mock.calls.map(([, data]) => data)
const mount = () => render(<DesktopPanel sandboxId="box" onClose={vi.fn()} />)
const click = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
const handler = async (_: string, { op }: { op: string }) => {
  if (op === 'desktop/status') return { status: 'stopped' }
  if (op === 'screenshot') return { image: 'sample', format: 'jpeg' }
  if (op === 'control/acquire' || op === 'control/renew') return {
    controlToken: op === 'control/acquire' ? 'temporary' : undefined,
    controlExpiresAt: new Date(Date.now() + 60000).toISOString(),
  }
  return { status: 'ok' }
}

beforeEach(() => { rpc.mockImplementation(handler) })
afterEach(() => { cleanup(); rpc.mockReset(); vi.useRealTimers() })

describe('Desktop handoff', () => {
  it('requires a deliberate start, masks the frame, and keeps viewing separate from input', async () => {
    expect(desktopEnabled({ config: { computer_use: 'false' } } as unknown as SandboxInstance)).toBe(false)
    expect(desktopEnabled({ config: { computer_use: true } } as unknown as SandboxInstance)).toBe(true)
    const { unmount } = mount()
    expect(rpc).not.toHaveBeenCalled()
    click('Open desktop')
    const frame = await screen.findByRole('img')
    expect(frame.closest('[data-ph-block]')).not.toBeNull()
    expect(calls().map((m) => m.op)).toEqual(['desktop/status', 'desktop/start', 'screenshot'])
    Object.defineProperties(frame, { naturalWidth: { value: 1440 }, naturalHeight: { value: 900 } })
    vi.spyOn(frame, 'getBoundingClientRect').mockReturnValue({ left: 6, top: 10, width: 360, height: 225 } as DOMRect)
    fireEvent.click(frame, { clientX: 75, clientY: 50 })
    expect(calls()).toHaveLength(3)
    click('Take control')
    await screen.findByText('Release control')
    fireEvent.click(frame, { clientX: 75, clientY: 50 })
    await waitFor(() => expect(screen.getByRole('textbox').hasAttribute('disabled')).toBe(false))
    expect(calls().at(-1)).toEqual({ sandboxId: 'box', op: 'mouse/click', button: 'left', x: 276, y: 160, controlToken: 'temporary' })
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'guest text' } })
    click('Type')
    await waitFor(() => expect((screen.getByRole('textbox') as HTMLInputElement).value).toBe(''))
    expect(calls().at(-1)).toMatchObject({ op: 'keyboard/type', text: 'guest text', controlToken: 'temporary' })
    click('Extend to 60s')
    await waitFor(() => expect(screen.getByRole('textbox').hasAttribute('disabled')).toBe(false))
    expect(calls().at(-1)).toMatchObject({ op: 'control/renew', controlToken: 'temporary' })
    unmount()
    expect(calls().at(-1)).toEqual({ sandboxId: 'box', op: 'control/release', controlToken: 'temporary' })
    expect(JSON.stringify(localStorage)).not.toContain('temporary')
  })

  it('releases on blur, clears the frame and stops polling', async () => {
    vi.useFakeTimers()
    rpc.mockResolvedValueOnce({ status: 'ready' })
    mount()
    await act(async () => { click('Open desktop') })
    expect(calls().map((r) => r.op)).toEqual(['desktop/status', 'screenshot'])
    await act(async () => { click('Take control') })
    fireEvent.blur(window)
    expect(screen.queryByRole('img')).toBeNull()
    expect(calls().at(-1).op).toBe('control/release')
    const count = calls().length
    await act(() => vi.advanceTimersByTimeAsync(65000))
    expect(calls()).toHaveLength(count)
  })

  it('expires without auto-renewal and never submits stale input', async () => {
    vi.useFakeTimers()
    mount()
    await act(async () => { click('Open desktop') })
    await act(async () => { click('Take control') })
    await act(() => vi.advanceTimersByTimeAsync(60500))
    expect(screen.queryByRole('textbox')).toBeNull()
    expect(screen.getByText('View only')).toBeTruthy()
    expect(calls().filter((r) => r.op.startsWith('control')).map((r) => r.op)).toEqual(['control/acquire', 'control/release'])
  })

  it('does not replay a failed input or display server details', async () => {
    mount()
    click('Open desktop')
    await screen.findByRole('img')
    click('Take control')
    await screen.findByRole('textbox')
    rpc.mockRejectedValueOnce(new Error('private diagnostics'))
    click('Enter')
    await screen.findByText(/Control interrupted/)
    expect(screen.queryByRole('textbox')).toBeNull()
    expect(document.body.textContent).not.toContain('private diagnostics')
    expect(calls().filter((m) => m.op === 'keyboard/key')).toHaveLength(1)
  })
})
