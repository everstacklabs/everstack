// @vitest-environment jsdom

import { act, cleanup, fireEvent, render, screen, waitFor, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const navigate = vi.fn()
const mutate = vi.fn()
/**
 * What a managed gateway lists for a plan like Basic: three sizes, each with
 * the plan's own disk. The disk is deliberately not the 20 GB the static
 * catalog has, so a test that passes is one that sent what was listed.
 */
const BASIC_SIZES = [
  { id: 'nano', cpu: 0.5, memoryMb: 512, diskMb: 10240 },
  { id: 'small', cpu: 1, memoryMb: 1024, diskMb: 10240 },
  { id: 'medium', cpu: 2, memoryMb: 2048, diskMb: 10240 },
]
const ALL_SIZES = [
  ...BASIC_SIZES,
  { id: 'large', cpu: 4, memoryMb: 4096, diskMb: 20480 },
  { id: 'xlarge', cpu: 8, memoryMb: 8192, diskMb: 20480 },
]
type Machines = { data?: { sizes: typeof BASIC_SIZES; customSizes: boolean; machineClass: string }; isLoading: boolean; isError?: boolean }
const listed = (sizes: typeof BASIC_SIZES): Machines => ({ data: { sizes, customSizes: false, machineClass: 'linux-cpu' }, isLoading: false })

const AGENTS = [
  { id: 'claude', name: 'Claude Code', vendor: 'Anthropic', icon: 'simple-icons:claude', loginHint: 'Sign in with your Claude account when it starts.', recommendedMemoryMb: '1024' },
  { id: 'codex', name: 'Codex', vendor: 'OpenAI', icon: 'simple-icons:openai', loginHint: 'Run `codex login --device-auth` to sign in.', recommendedMemoryMb: '2048' },
]

// A managed gateway says "cloud" for every tenant, whatever plan it is on.
const CLOUD = { tier: 'cloud', sandbox_billing_enabled: true }
const state = {
  can: true,
  managed: true,
  license: CLOUD,
  machines: listed(BASIC_SIZES),
  source: undefined as Record<string, unknown> | undefined,
  agents: [] as typeof AGENTS,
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
  useSandboxMachines: () => state.machines,
  useSandboxCodingAgents: () => ({ data: state.agents, isLoading: false }),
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
vi.mock('@iconify/react', () => ({ Icon: () => null }))
vi.mock('@/hooks/gateway/use-runtime-config', () => ({ useRuntimeConfigSection: () => ({ data: undefined }) }))
vi.mock('@/hooks/license/use-license-status', () => ({ useLicenseStatus: () => ({ data: { license: state.license }, isLoading: false }) }))
vi.mock('@/hooks/integrations/use-github', () => ({
  useGitHubInstallations: () => ({ data: [], isLoading: false }),
  useGitHubRepositories: () => ({ data: undefined, isLoading: false }),
  useGitHubRepositorySearch: () => ({ repositories: undefined, total: 0, isLoading: false, isError: false, refetch: () => {} }),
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
  Object.assign(state, { can: true, managed: true, license: CLOUD, machines: listed(BASIC_SIZES), source: undefined, agents: [] })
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
    // The size is the listed one, disk and all; no retention is asked for, so none is in the line.
    expect(code().textContent).toBe('$evs sandbox create --name bold-bee-2 --template ubuntu --cpu 1 --memory-mb 1024 --disk-mb 10240 --network-mode allow')
    expect(screen.getByRole('button', { name: 'Start bold-bee-2' })).toBeTruthy()
    expect(screen.getByText('picked for you')).toBeTruthy()
    for (const label of ['Name', 'Image', 'Size', 'Network', 'Code', 'Storage', 'SSH', 'Desktop', 'Tailnet', 'Commands', 'Labels', 'Kept for']) {
      expect(screen.getByText(label)).toBeTruthy()
    }
    expect(screen.getByText('small')).toBeTruthy()
    expect(screen.getByText(/About/).textContent).toContain('$0.0666 an hour')
  })

  it('does not take a plan from the "cloud" a managed gateway answers for everyone', () => {
    render(<SandboxCreatePage />)
    // The retention is the gateway's to apply: no choices made up from a plan that is not one.
    expect(screen.getByText('The plan default')).toBeTruthy()
    expect(screen.getByText('applied by the gateway')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Change kept for' })).toBeNull()
    expect(document.body.textContent).not.toMatch(/cloud plan/i)
    expect(document.body.textContent).not.toMatch(/1 day/)
    // Nothing is claimed about when it stops, because nothing about it is sent.
    expect(document.body.textContent).not.toMatch(/Stops after/)
    for (const name of ['Node', 'Python', 'Go']) {
      fireEvent.mouseDown(screen.getByRole('tab', { name }))
      expect(code().textContent).not.toMatch(/retention/i)
    }
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    // Left out of what goes over the wire, so the gateway applies the plan's own.
    expect(JSON.parse(JSON.stringify(sent()))).not.toHaveProperty('idleRetentionSeconds')
    expect(sent()).not.toHaveProperty('autoStopInterval')
  })

  it('offers the sizes the gateway lists for the plan, and sends one exactly as listed', () => {
    // A Scale tenant: the license still says "cloud", the list says every size.
    state.machines = listed(ALL_SIZES)
    render(<SandboxCreatePage />)
    open('Change size')
    expect(screen.getAllByRole('radio').map((radio) => radio.textContent)).toEqual(
      ['nano', 'small', 'medium', 'large', 'xlarge'].map((id) => expect.stringContaining(id)),
    )
    expect(screen.getByText(/The fixed sizes your plan can start\./)).toBeTruthy()
    expect(document.body.textContent).not.toMatch(/cloud plan/i)
    fireEvent.click(screen.getByRole('radio', { name: /xlarge/ }))
    expect(code().textContent).toContain('--cpu 8 --memory-mb 8192 --disk-mb 20480')
    fireEvent.click(screen.getByRole('radio', { name: /medium/ }))
    // medium's disk is the plan's 10 GB, not the 20 GB of the page's own catalog.
    expect(code().textContent).toContain('--cpu 2 --memory-mb 2048 --disk-mb 10240')
    expect(screen.getByText(/About/).textContent).toContain('$0.1332 an hour')
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ cpuLimit: 2, memoryMb: 2048, diskMb: 10240 })
    expect(sent()).not.toHaveProperty('machineClass')
  })

  it('waits for the size list, then falls back to the smallest size if it never comes', () => {
    state.machines = { isLoading: true }
    const { unmount } = render(<SandboxCreatePage />)
    expect(screen.getByText('Getting things ready')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Start/ })).toBeNull()
    unmount()

    for (const machines of [{ isLoading: false, isError: true }, listed([])] as Machines[]) {
      state.machines = machines
      const view = render(<SandboxCreatePage />)
      open('Change size')
      expect(screen.getAllByRole('radio')).toHaveLength(1)
      expect(screen.getByRole('radio', { name: /nano/ }).getAttribute('aria-checked')).toBe('true')
      expect(screen.getByText(/Your plan's sizes could not be loaded, so only the smallest is offered\./)).toBeTruthy()
      expect((screen.getByRole('button', { name: /^Start/ }) as HTMLButtonElement).disabled).toBe(false)
      view.unmount()
    }
  })

  it('reads a self-hosted plan from the license: its retention, and when an idle sandbox stops', () => {
    state.managed = false
    state.license = { tier: 'basic', sandbox_billing_enabled: false }
    render(<SandboxCreatePage />)
    // One retention on this plan: it is said, and cannot be changed.
    expect(screen.getByText('7 days idle')).toBeTruthy()
    expect(screen.getByText('fixed on the Basic plan')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Change kept for' })).toBeNull()
    expect(code().textContent).toContain('--idle-retention-seconds 604800')
    // What stops it is the retention that is sent, not a figure of the page's own.
    expect(screen.getByText(/Stops after/).textContent).toContain('Stops after 7 days idle.')
    expect(document.body.textContent).not.toContain('15 minutes')
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ idleRetentionSeconds: 604800 })
    expect(sent()).not.toHaveProperty('autoStopInterval')
  })

  it('claims no idle stop for a sandbox with no expiration', () => {
    state.managed = false
    state.license = { tier: 'enterprise', sandbox_billing_enabled: false }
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
      diskMb: 10240,
      timeoutSeconds: 300,
      networkMode: 'allow',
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
      config: { cpu_limit: 2, memory_mb: 2048, disk_mb: 10240, network_mode: 'deny', git_repo_url: 'acme/storefront', git_branch: 'main' },
    }
    render(<SandboxCreatePage recreateFromSandboxId="sbx_keen" />)
    expect(screen.getByRole('heading', { name: 'Recreate keen-owl' })).toBeTruthy()
    expect(screen.getByText('keen-owl stays as it is')).toBeTruthy()
    // The name has a space in it, so the way in over SSH quotes it too.
    expect(screen.getByText("evs sandbox ssh 'keen-owl (edited)'")).toBeTruthy()
    expect(code().textContent).toContain(`--name 'keen-owl (edited)' --image ghcr.io/acme/app:1.4 --cpu 2 --memory-mb 2048 --disk-mb 10240 --network-mode deny`)
    expect(code().textContent).toContain('--git-repo-url acme/storefront --git-branch main --ssh-enabled')
    expect(screen.getByText('medium')).toBeTruthy()
    expect(screen.getByText('No internet')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ name: 'keen-owl (edited)', image: 'ghcr.io/acme/app:1.4', sshEnabled: true, gitRepoUrl: 'acme/storefront' })
    expect(sent().templateId).toBeUndefined()
  })

  it('will not copy a size the plan does not list, and says to pick one that it does', () => {
    // The original has the 20 GB disk of an older catalog; the plan now lists medium with 10 GB.
    state.source = { id: 'sbx_keen', name: 'keen-owl', image: 'ghcr.io/acme/app:1.4', config: { cpu_limit: 2, memory_mb: 2048, disk_mb: 20480 } }
    render(<SandboxCreatePage recreateFromSandboxId="sbx_keen" />)
    expect(screen.getByText('Custom')).toBeTruthy()
    expect(screen.getByText('Choose one of the supported fixed sandbox sizes')).toBeTruthy()
    expect((screen.getByRole('button', { name: /^Start/ }) as HTMLButtonElement).disabled).toBe(true)
    open('Change size')
    fireEvent.click(screen.getByRole('radio', { name: /medium/ }))
    expect((screen.getByRole('button', { name: /^Start/ }) as HTMLButtonElement).disabled).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ cpuLimit: 2, memoryMb: 2048, diskMb: 10240 })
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
    state.license = { tier: 'cloud', sandbox_billing_enabled: false }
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

  it('has no coding agent row on a gateway that lists none', () => {
    render(<SandboxCreatePage />)
    expect(screen.queryByText('Coding agent')).toBeNull()
    expect(screen.queryByRole('button', { name: /coding agent/i })).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(JSON.parse(JSON.stringify(sent()))).not.toHaveProperty('codingAgent')
  })

  it('starts on a plain shell, and sends the coding agent that is picked', () => {
    state.agents = AGENTS
    render(<SandboxCreatePage />)
    expect(screen.getByText('Coding agent')).toBeTruthy()
    expect(screen.getByText('plain shell')).toBeTruthy()
    open('Add coding agent')
    expect(screen.getAllByRole('radio').map((radio) => radio.textContent)).toEqual([
      expect.stringContaining('None'),
      expect.stringContaining('Claude Code'),
      expect.stringContaining('Codex'),
    ])
    expect(screen.getByRole('radio', { name: /None/ }).getAttribute('aria-checked')).toBe('true')
    expect(screen.queryByRole('textbox')).toBeNull()

    fireEvent.click(screen.getByRole('radio', { name: /Codex/ }))
    expect(screen.getByRole('radio', { name: /Codex/ }).getAttribute('aria-checked')).toBe('true')
    // How to sign in, with the command in mono; no key is asked for here.
    expect(screen.getByText('codex login --device-auth').className).toContain('font-mono')
    expect(screen.queryByRole('textbox')).toBeNull()
    expect(code().textContent).toContain('--coding-agent codex')
    expect(screen.queryByText(/The CLI can't set/)).toBeNull()

    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ codingAgent: 'codex' })
  })

  it('warns, without blocking Start or changing the size, when the agent needs more memory than the size has', () => {
    state.agents = AGENTS
    render(<SandboxCreatePage />)
    open('Add coding agent')
    // small has 1 GB: enough for Claude Code, not for Codex.
    fireEvent.click(screen.getByRole('radio', { name: /Claude Code/ }))
    expect(screen.queryByText(/needs about/)).toBeNull()
    expect(screen.getByText('starts in the first terminal')).toBeTruthy()
    fireEvent.click(screen.getByRole('radio', { name: /Codex/ }))
    expect(screen.getByText(/^Codex needs about 2.GB of memory; this size has 1.GB\.$/)).toBeTruthy()
    expect(screen.getByText('needs 2 GB')).toBeTruthy()
    expect(screen.getByText('small')).toBeTruthy()
    expect((screen.getByRole('button', { name: /^Start/ }) as HTMLButtonElement).disabled).toBe(false)
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ codingAgent: 'codex', memoryMb: 1024 })
  })

  it('carries the coding agent of a copied sandbox when it is still listed', () => {
    state.agents = AGENTS
    state.source = { id: 'sbx_keen', name: 'keen-owl', image: 'ghcr.io/acme/app:1.4', config: { coding_agent: 'claude' } }
    render(<SandboxCreatePage recreateFromSandboxId="sbx_keen" />)
    expect(screen.getByText('Claude Code')).toBeTruthy()
    expect(screen.getByText('starts in the first terminal')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: /^Start/ }))
    expect(sent()).toMatchObject({ codingAgent: 'claude' })
  })

  it('tells a role that cannot create that it cannot', () => {
    state.can = false
    render(<SandboxCreatePage />)
    expect(screen.getByText('You cannot start a sandbox here')).toBeTruthy()
    expect(screen.queryByRole('button', { name: /^Start/ })).toBeNull()
  })
})
