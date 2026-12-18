// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { SandboxInstance } from '@/server/sandbox'
import { SavedSize } from './saved-size'

vi.mock('@/hooks/auth/use-auth', () => ({ useSession: () => ({ data: { user: { organizations: [{ id: 'org' }] } } }) }))
vi.mock('@/hooks/deployments/use-sandbox', () => ({ SANDBOX_INSTANCES_KEY: ['sandbox-instances'] }))
vi.mock('@/hooks/gateway/use-runtime-config', () => ({ useRuntimeConfigSection: () => ({ data: {} }) }))
vi.mock('./use-sandbox-billed', () => ({ useSandboxBilled: () => true }))
vi.mock('./settings-rows', () => ({
  SettingsSelect: ({ value, onChange, options }: { value: string; onChange: (s: string) => void; options: { value: string; label: string }[] }) =>
    <select value={value} onChange={(e) => onChange(e.target.value)}>{options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}</select>,
}))

const box = {
  id: 'box', resizeRevision: 'saved', config: { cpuLimit: 1, memoryMb: 1024, diskMb: 20480 },
  continuity: { saveState: 'verified' },
} as unknown as SandboxInstance
const sizes = [
  { id: 'nano', cpu: 0.5, memoryMb: 512, diskMb: 20480 },
  { id: 'small', cpu: 1, memoryMb: 1024, diskMb: 20480 },
  { id: 'different', cpu: 2, memoryMb: 2048, diskMb: 40960 },
]

afterEach(() => { cleanup(); vi.unstubAllGlobals() })

describe('Size on next start', () => {
  it('does not offer an unsafe resize', () => {
    for (const props of [{ billingStartedAt: 'now' }, { resizeRevision: '' }, { continuity: { saveState: 'unavailable' } }]) {
      const { container } = render(<SavedSize sizes={sizes} instance={{ ...box, ...props }} />)
      expect(container.textContent).toBe('')
    }
  })
  it('allows project settings to explain why no compatible sizes are available', () => {
    render(<SavedSize instance={box} sizes={sizes.slice(1)} unavailable="No compatible sizes" />)
    expect(screen.getByText('No compatible sizes')).toBeTruthy()
    expect(screen.queryByRole('combobox')).toBeNull()
  })
  it('keeps the size comparison without prices when Hosting hides pricing', () => {
    const client = new QueryClient()
    render(<QueryClientProvider client={client}><SavedSize instance={box} sizes={sizes} showPrices={false} /></QueryClientProvider>)
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'nano' } })
    expect(document.body.textContent).toContain('1 vCPU, 1 GB → 0.5 vCPU, 512 MB')
    expect(document.body.textContent).not.toMatch(/Estimated hourly rate|[€$£]|billing/)
  })
  it('displays the actual catalog, estimates and disk constraint, and sends a single fenced request', async () => {
    const fetch = vi.fn().mockResolvedValue(new Response('{}', { status: 409 }))
    vi.stubGlobal('fetch', fetch)
    const qc = new QueryClient()
    const invalidated = vi.spyOn(qc, 'invalidateQueries')
    render(<QueryClientProvider client={qc}><SavedSize instance={box} sizes={sizes} /></QueryClientProvider>)
    const button = screen.getByRole('button', { name: 'Save size' })
    expect(button.hasAttribute('disabled')).toBe(true)
    expect(screen.getAllByRole('option')).toHaveLength(2)
    fireEvent.change(screen.getByRole('combobox'), { target: { value: 'nano' } })
    expect(fetch).not.toHaveBeenCalled()
    expect(document.body.textContent).toContain('1 vCPU, 1 GB → 0.5 vCPU, 512 MB')
    expect(document.body.textContent).toContain('Estimated hourly rate')
    fireEvent.click(button)
    await screen.findByRole('alert')
    await waitFor(() => expect(invalidated).toHaveBeenCalledTimes(2))
    expect(fetch).toHaveBeenCalledTimes(1)
    expect(fetch.mock.calls[0][0]).toMatch(/\/ResizeSandbox$/)
    expect(JSON.parse(fetch.mock.calls[0][1].body)).toEqual({ sandboxId: 'box', expectedRevision: 'saved', cpuMillicores: 500, memoryMb: 512 })
  })
})
