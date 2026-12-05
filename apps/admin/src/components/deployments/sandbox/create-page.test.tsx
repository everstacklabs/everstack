// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const navigate = vi.fn()
const mutate = vi.fn()
const state = {
  can: true,
  managed: true,
  source: undefined as Record<string, unknown> | undefined,
}

vi.mock('@tanstack/react-router', () => ({
  useNavigate: () => navigate,
  Link: ({ children, to }: { children: React.ReactNode; to: string }) => <a href={to}>{children}</a>,
}))
vi.mock('@/hooks/auth/use-permissions', () => ({ usePermissions: () => ({ can: () => state.can, isLoading: false }) }))
vi.mock('@/hooks/deployments/use-sandbox', () => ({
  useCreateSandbox: () => ({ mutate, isPending: false, error: null }),
  useSandboxInstance: (id: string | undefined) => ({ data: id ? state.source : undefined, isLoading: false }),
  useSandboxInstances: () => ({ data: { instances: [{ name: 'bold-bee' }], total: 1 }, isLoading: false }),
  useSandboxTemplates: () => ({
    data: [
      {
        id: 'tpl_ubuntu',
        slug: 'ubuntu',
        name: 'Ubuntu',
        description: '',
        image: 'ghcr.io/everstacklabs/sandbox:fullstack',
        cpuLimit: 1,
        memoryMb: 512,
        diskMb: 1024,
        timeoutSeconds: 300,
        networkMode: 'allow',
      },
    ],
    isLoading: false,
  }),
}))
vi.mock('@/hooks/gateway/use-runtime-config', () => ({ useRuntimeConfigSection: () => ({ data: undefined }) }))
vi.mock('@/hooks/license/use-license-status', () => ({ useLicenseStatus: () => ({ data: { license: state.license }, isLoading: false }) }))
vi.mock('@/hooks/integrations/use-github', () => ({
  useGitHubInstallations: () => ({ data: [], isLoading: false }),
  useGitHubRepositories: () => ({ data: undefined, isLoading: false }),
  useGitHubBranches: () => ({ data: [], isLoading: false }),
}))
vi.mock('@/lib/cloud-mode', () => ({ isCloudManaged: () => state.managed, getCloudBillingUrl: () => 'https://cloud.example/billing' }))
vi.mock('@/components/billing/plan-limit-notice', () => ({ PlanLimitNotice: () => null }))
vi.mock('@/lib/shiki', () => ({ highlightColors: async (code: string) => Array.from(code, () => '#A6E3A1') }))

import { SandboxCreatePage } from './create-page'

// The sliding tab indicator and the popovers measure themselves; jsdom has neither.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
} as unknown as typeof ResizeObserver
window.matchMedia ??= ((query: string) => ({
  matches: false,
  media: query,
  onchange: null,
  addEventListener() {},
  removeEventListener() {},
  addListener() {},
  removeListener() {},
  dispatchEvent: () => false,
})) as typeof window.matchMedia

const writeText = vi.fn(async (_text: string) => undefined)
Object.defineProperty(navigator, 'clipboard', { value: { writeText }, configurable: true })

const SECRET = 'tskey-auth-kTESTSECRET-do-not-leak'

beforeEach(() => {
  // "bold-bee" is taken above, so the picked name is the next one.
  vi.spyOn(Math, 'random').mockReturnValue(0)
})
afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  navigate.mockReset()
  mutate.mockReset()
  writeText.mockClear()
})

const code = () => document.querySelector('[data-slot="sandbox-line"]') as HTMLElement
const tab = async (name: string) => {
  await act(async () => {
    fireEvent.mouseDown(screen.getByRole('tab', { name }))
  })
}
const open = (name: string) => fireEvent.click(screen.getByRole('button', { name }))
const sent = () => mutate.mock.calls[0]![0] as Record<string, unknown>

describe('SandboxCreatePage', () => {
  it('opens on a named Ubuntu sandbox, with the line that starts it', () => {
    render(<SandboxCreatePage />)
    expect(screen.getByRole('heading', { name: 'Start a sandbox' })).toBeTruthy()
    expect(screen.getByText('Everything it starts with. Change a row and the line follows.')).toBeTruthy()
    expect(code().textContent).toBe('$evs sandbox create --name bold-bee-2 --template ubuntu --cpu 1 --memory-mb 1024 --disk-mb 20480 --network-mode allow --idle-retention-seconds 604800')
    expect(screen.getByRole('button', { name: 'Start bold-bee-2' })).toBeTruthy()
    expect(screen.getByText('picked for you')).toBeTruthy()
    for (const label of ['Name', 'Image', 'Size', 'Network', 'Code', 'Storage', 'SSH', 'Desktop', 'Tailnet', 'Commands', 'Labels', 'Kept for']) {
      expect(screen.getByText(label)).toBeTruthy()
    }
    // One retention on this plan: it is said, and cannot be changed.
    expect(screen.getByText('7 days idle')).toBeTruthy()
    expect(screen.getByText('fixed on the Basic plan')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Change kept for' })).toBeNull()
    expect(screen.getByText(/About/).textContent).toContain('$0.07 an hour')
    // What stops it is the retention that is sent, not a figure of the page's own.
    expect(screen.getByText(/About/).textContent).toContain('Stops after 7 days idle.')
    expect(document.body.textContent).not.toContain('15 minutes')
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ idleRetentionSeconds: 604800 })
    expect(sent()).not.toHaveProperty('autoStopInterval')
  })

  it('claims no idle stop for a sandbox with no expiration', () => {
    render(<SandboxCreatePage />)
    expect(screen.getByText('No expiration')).toBeTruthy()
    expect(document.body.textContent).not.toMatch(/Stops after/)
    expect(code().textContent).toContain('--idle-retention-seconds -1')
  })

  it('follows a switch: SSH on adds the flag', () => {
    render(<SandboxCreatePage />)
    expect(code().textContent).not.toContain('--ssh-enabled')
    fireEvent.click(screen.getByRole('switch', { name: 'SSH' }))
    expect(code().textContent).toContain('--ssh-enabled')
    expect(screen.getByText('evs sandbox ssh bold-bee-2')).toBeTruthy()
  })

  it('changes the network from its row: the open internet or none, and no host list to write', () => {
    render(<SandboxCreatePage />)
    open('Change network')
    expect(screen.getAllByRole('radio').map((radio) => radio.textContent)).toEqual([
      expect.stringContaining('Full outbound access'),
      expect.stringContaining('No internet'),
    ])
    expect(screen.queryByRole('textbox', { name: /host/i })).toBeNull()
    fireEvent.click(screen.getByRole('radio', { name: /No internet/ }))
    expect(code().textContent).toContain('--network-mode deny')
    const field = screen.getByRole('textbox', { name: 'Add a private range' })
    fireEvent.change(field, { target: { value: '10.0.0.0/8' } })
    fireEvent.keyDown(field, { key: 'Enter' })
    expect(within(screen.getByRole('list', { name: 'Private ranges let through' })).getByText('10.0.0.0/8')).toBeTruthy()
    expect(screen.getByText(/The CLI can't set private ranges yet/)).toBeTruthy()
    // The command cannot block egress, so it stays on deny and never opens the sandbox up.
    expect(code().textContent).toContain('--network-mode deny')
    expect(screen.getByRole('radio', { name: /No internet/ }).getAttribute('aria-checked')).toBe('true')

    // A range needs a network to be reached over: allow, with all other egress blocked.
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ networkMode: 'allow', networkBlockAll: true, networkAllowCidrs: ['10.0.0.0/8'] })
    expect(sent()).not.toHaveProperty('allowedHosts')
  })

  it('opens a row from its value in the line', () => {
    render(<SandboxCreatePage />)
    expect(screen.queryByRole('radiogroup', { name: 'Network' })).toBeNull()
    fireEvent.click(within(code()).getByRole('button', { name: 'allow' }))
    expect(screen.getByRole('radiogroup', { name: 'Network' })).toBeTruthy()
  })

  it('never shows or copies the tailnet key, and sends it on Start', async () => {
    render(<SandboxCreatePage />)
    open('Add tailnet')
    const key = screen.getByLabelText('Tailscale auth key') as HTMLInputElement
    expect(key.type).toBe('password')
    fireEvent.change(key, { target: { value: SECRET } })
    expect(screen.getByText('Joins at start')).toBeTruthy()
    expect(screen.getByText(/The CLI can't set the tailnet key yet/)).toBeTruthy()

    for (const [name, reads] of [
      ['Node', 'process.env.TAILSCALE_AUTH_KEY'],
      ['Python', 'os.environ["TAILSCALE_AUTH_KEY"]'],
      ['Go', 'os.Getenv("TAILSCALE_AUTH_KEY")'],
      ['evs CLI', 'evs sandbox create'],
    ] as const) {
      await tab(name)
      await waitFor(() => expect(code().textContent).toContain(reads))
      expect(code().textContent).not.toContain(SECRET)
      fireEvent.click(screen.getByRole('button', { name: 'Copy' }))
      expect(writeText.mock.calls.at(-1)![0]).toContain(reads)
    }
    for (const [text] of writeText.mock.calls) expect(text).not.toContain(SECRET)
    expect(document.body.textContent).not.toContain(SECRET)
    expect(window.location.href).not.toContain(SECRET)

    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent().tailscaleAuthKey).toBe(SECRET)
  })

  it('starts the sandbox the line describes, then opens it', () => {
    render(<SandboxCreatePage />)
    fireEvent.click(screen.getByRole('button', { name: 'Start bold-bee-2' }))
    expect(mutate).toHaveBeenCalledTimes(1)
    expect(sent()).toMatchObject({
      name: 'bold-bee-2',
      templateId: 'tpl_ubuntu',
      cpuLimit: 1,
      memoryMb: 1024,
      diskMb: 20480,
      timeoutSeconds: 300,
      networkMode: 'allow',
      idleRetentionSeconds: 604800,
    })
    // A second press while the first is out is the same press.
    fireEvent.click(screen.getByRole('button', { name: 'Start bold-bee-2' }))
    expect(mutate).toHaveBeenCalledTimes(1)

    const { onSuccess } = mutate.mock.calls[0]![1] as { onSuccess: (created: { id: string }) => void }
    onSuccess({ id: 'sbx_123' })
    expect(navigate).toHaveBeenCalledWith({ to: '/deployments/sandboxes/$sandboxId', params: { sandboxId: 'sbx_123' }, replace: true })
  })

  it('can be pressed again after a start that failed', () => {
    render(<SandboxCreatePage />)
    fireEvent.click(screen.getByRole('button', { name: 'Start bold-bee-2' }))
    const { onError } = mutate.mock.calls[0]![1] as { onError: (error: Error) => void }
    onError(new Error('The gateway is restarting'))
    fireEvent.click(screen.getByRole('button', { name: 'Start bold-bee-2' }))
    expect(mutate).toHaveBeenCalledTimes(2)
  })

  it('copies another sandbox: its image, its name, its settings', () => {
    state.source = {
      id: 'sbx_keen',
      name: 'keen-owl',
      image: 'ghcr.io/acme/app:1.4',
      sshEnabled: true,
      config: { cpu_limit: 2, memory_mb: 2048, disk_mb: 20480, network_mode: 'deny', git_repo_url: 'acme/storefront', git_branch: 'main' },
    }
    render(<SandboxCreatePage recreateFromSandboxId="sbx_keen" />)
    expect(screen.getByRole('heading', { name: 'Recreate keen-owl' })).toBeTruthy()
    expect(screen.getByText('keen-owl stays as it is')).toBeTruthy()
    // The name has a space in it, so the way in over SSH quotes it too.
    expect(screen.getByText("evs sandbox ssh 'keen-owl (edited)'")).toBeTruthy()
    expect(code().textContent).toContain(`--name 'keen-owl (edited)' --image ghcr.io/acme/app:1.4 --cpu 2 --memory-mb 2048 --disk-mb 20480 --network-mode deny`)
    expect(code().textContent).toContain('--git-repo-url acme/storefront --git-branch main --ssh-enabled')
    expect(screen.getByText('medium')).toBeTruthy()
    expect(screen.getByText('No internet')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ name: 'keen-owl (edited)', image: 'ghcr.io/acme/app:1.4', sshEnabled: true, gitRepoUrl: 'acme/storefront' })
    expect(sent().templateId).toBeUndefined()
  })

  it('keeps a copied sandbox on its allow-listed hosts, without a list to edit, and lets it leave', () => {
    state.source = {
      id: 'sbx_keen',
      name: 'keen-owl',
      image: 'ghcr.io/acme/app:1.4',
      config: { network_mode: 'whitelist', allowed_hosts: ['api.example.com'] },
    }
    render(<SandboxCreatePage recreateFromSandboxId="sbx_keen" />)
    expect(screen.getByText('Allow-listed hosts')).toBeTruthy()
    // The row says where it came from, short enough to read in one line.
    expect(screen.getByText('kept from keen-owl')).toBeTruthy()
    expect(code().textContent).toContain('--network-mode whitelist')
    expect(document.body.textContent).not.toContain('api.example.com')

    open('Change network')
    const kept = screen.getByRole('radio', { name: /Allow-listed hosts/ })
    expect(kept.textContent).toContain('kept from keen-owl; its host list is not copied')
    expect(kept.getAttribute('aria-checked')).toBe('true')
    expect(screen.queryByRole('textbox', { name: /host/i })).toBeNull()
    fireEvent.click(screen.getByRole('radio', { name: /No internet/ }))
    expect(code().textContent).toContain('--network-mode deny')
    // Still there to go back to.
    fireEvent.click(screen.getByRole('radio', { name: /Allow-listed hosts/ }))

    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ networkMode: 'whitelist' })
    expect(sent()).not.toHaveProperty('allowedHosts')
  })

  it('says so when the sandbox to copy is gone', () => {
    render(<SandboxCreatePage recreateFromSandboxId="sbx_gone" />)
    expect(screen.getByText('That sandbox could not be read')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Start/ })).toBeNull()
  })

  it('will not start while sandbox compute is paused, and points at billing', () => {
    state.license = { tier: 'basic', sandbox_billing_enabled: false }
    const opened = vi.spyOn(window, 'open').mockReturnValue(null)
    render(<SandboxCreatePage />)
    expect(screen.getByText('Sandbox compute is paused')).toBeTruthy()
    expect((screen.getByRole('button', { name: /^Start/ }) as HTMLButtonElement).disabled).toBe(true)
    fireEvent.click(screen.getByRole('button', { name: /Open Billing/ }))
    expect(opened).toHaveBeenCalledWith('https://cloud.example/billing', '_blank', 'noopener')
    expect(mutate).not.toHaveBeenCalled()
  })

  it('does not ask a self-hosted gateway about billing, and lets it set any size', () => {
    state.managed = false
    state.license = { tier: 'free', sandbox_billing_enabled: false }
    render(<SandboxCreatePage />)
    expect(screen.queryByText('Sandbox compute is paused')).toBeNull()
    expect((screen.getByRole('button', { name: /^Start/ }) as HTMLButtonElement).disabled).toBe(false)
    // The template's own size, which is none of the named ones.
    expect(screen.getByText('Custom')).toBeTruthy()
    open('Change size')
    // No further than the gateway gives: it ignores more than 8 vCPU or 8192 MB.
    const cpu = screen.getByLabelText('CPU') as HTMLInputElement
    const memory = screen.getByLabelText('Memory (MB)') as HTMLInputElement
    expect([cpu.max, cpu.step, memory.max, memory.step]).toEqual(['8', '0.5', '8192', '64'])
    fireEvent.change(cpu, { target: { value: '16' } })
    fireEvent.blur(cpu)
    fireEvent.change(memory, { target: { value: '32768' } })
    fireEvent.blur(memory)
    expect(cpu.value).toBe('8')
    expect(memory.value).toBe('8192')
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ cpuLimit: 8, memoryMb: 8192 })
  })

  it('tells a role that cannot create that it cannot', () => {
    state.can = false
    render(<SandboxCreatePage />)
    expect(screen.getByText('You cannot start a sandbox here')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Start/ })).toBeNull()
  })
})
