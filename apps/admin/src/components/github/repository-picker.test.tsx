// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { RepositoryPicker } from './repository-field'
import { RepositoryPickerView, type RepositoryPickerViewProps } from './repository-picker'
import { parseGitHubRepo } from './repo'
import { cloneInstallationId, planAllowsPrivateRepos, privateRepoPlanName } from '@/lib/private-repo-plan'

const asked = vi.hoisted(() => [] as string[])

vi.mock('@iconify/react', () => ({ Icon: () => null }))
// The wired picker's reads: one connected account sharing three repositories.
vi.mock('@/hooks/integrations/use-github', () => ({
  useGitHubInstallations: () => ({ data: [{ installationId: 7, accountLogin: 'acme', accountType: 'Organization', repositorySelection: 'all' }], isLoading: false }),
  // The gateway's search, stood in for: the installation's repositories that hold what was asked for.
  useGitHubRepositorySearch: (_installationId: number, search: string) => {
    asked.push(search)
    const all = [
      { id: 1, fullName: 'acme/site', private: false, defaultBranch: 'main' },
      { id: 2, fullName: 'acme/billing', private: true, defaultBranch: 'main' },
    ]
    const repositories = all.filter((repo) => repo.fullName.includes(search))
    return { repositories, total: repositories.length, isLoading: false, isError: false, refetch: () => {} }
  },
  useGitHubBranches: () => ({ data: undefined, isLoading: false }),
}))
vi.mock('@/hooks/license/use-license-status', () => ({ useLicenseStatus: () => ({ data: { license: { tier: 'free' }, gateway: { edition: 'cloud' } } }) }))

afterEach(cleanup)

const repos = [
  { id: '1', fullName: 'acme/site', private: false, defaultBranch: 'main' },
  { id: '2', fullName: 'acme/billing', private: true, defaultBranch: 'main' },
  { id: '3', fullName: 'acme/docs', private: false, defaultBranch: 'trunk' },
]

function open(props: Partial<RepositoryPickerViewProps> = {}) {
  const onSelect = vi.fn()
  render(
    <RepositoryPickerView
      value=""
      accounts={[{ id: '7', login: 'acme' }]}
      accountId="7"
      onAccountChange={() => {}}
      repos={repos}
      status="ready"
      onSelect={onSelect}
      {...props}
    />,
  )
  fireEvent.click(screen.getByRole('combobox', { name: 'Repository' }))
  return onSelect
}

it('lists the shared repositories and filters them as you type', () => {
  open()
  expect(screen.getAllByRole('option')).toHaveLength(3)
  fireEvent.change(screen.getByLabelText('Search repositories'), { target: { value: 'doc' } })
  expect(screen.getAllByRole('option').map((row) => row.textContent)).toEqual([expect.stringContaining('acme/docs')])
})

it('picks with the keyboard, skipping what cannot be chosen', () => {
  const onSelect = open({ privateLocked: { hint: 'Build plan' } })
  const search = screen.getByLabelText('Search repositories')
  // site, then docs: billing is private and locked.
  fireEvent.keyDown(search, { key: 'ArrowDown' })
  fireEvent.keyDown(search, { key: 'Enter' })
  expect(onSelect).toHaveBeenCalledWith(expect.objectContaining({ fullName: 'acme/docs' }), expect.objectContaining({ id: '7' }))
})

it('shows private repositories on a plan without them, disabled, with the upgrade hint', () => {
  const onSelect = open({ privateLocked: { hint: 'Build plan', href: '/settings/billing' } })
  const row = (name: string) => screen.getAllByRole('option').find((item) => item.textContent?.includes(name)) as HTMLButtonElement
  const locked = row('acme/billing')
  expect(locked.disabled).toBe(true)
  expect(locked.textContent).toContain('Build plan')
  fireEvent.click(locked)
  expect(onSelect).not.toHaveBeenCalled()
  expect(screen.getByText(/Private repositories need the Build plan or higher/)).toBeTruthy()
  expect(screen.getByRole('link', { name: 'See plans' }).getAttribute('href')).toBe('/settings/billing')
  // Public repositories stay open on every plan.
  expect(row('acme/site').disabled).toBe(false)
})

it('offers Connect GitHub in the dropdown when no account is connected', () => {
  open({ accounts: [], repos: [] })
  expect(screen.getByText('GitHub is not connected')).toBeTruthy()
  expect(screen.getByRole('link', { name: /Connect GitHub/ }).getAttribute('href')).toBe('/settings/integrations?integration=github')
  expect(screen.queryByLabelText('Search repositories')).toBeNull()
  // No typed address unless the form allows public repositories.
  expect(screen.queryByText('Use a public URL instead')).toBeNull()
})

it('offers a typed address only where the form takes one', () => {
  const onUrlModeChange = vi.fn()
  open({ onUrl: () => {}, onUrlModeChange })
  fireEvent.click(screen.getByText('Use a public URL instead'))
  expect(onUrlModeChange).toHaveBeenCalledWith(true)
})

it('sends an installation only when the plan includes private repositories', () => {
  expect(cloneInstallationId(42, true)).toBe(42)
  // The gateway asks for the plan whenever a clone carries an installation.
  expect(cloneInstallationId(42, false)).toBe(0)
  expect(planAllowsPrivateRepos('free')).toBe(false)
  expect(['basic', 'pro', 'enterprise'].map(planAllowsPrivateRepos)).toEqual([true, true, true])
  expect(privateRepoPlanName()).toBe('Build')
})

it('reads owner/repo and github.com addresses, and nothing else', () => {
  expect(parseGitHubRepo('acme/site')?.fullName).toBe('acme/site')
  expect(parseGitHubRepo('https://github.com/acme/site.git')?.fullName).toBe('acme/site')
  expect(parseGitHubRepo('https://gitlab.com/acme/site')).toBeNull()
  expect(parseGitHubRepo('')).toBeNull()
})

const rowOf = (name: string) => screen.getAllByRole('option').find((row) => row.textContent?.includes(name)) as HTMLButtonElement

it('hands a public repository back without an installation on a plan without private repositories', () => {
  // No `privateRepos` given: the instance's plan (free, above) decides.
  const onChange = vi.fn()
  render(<RepositoryPicker value="" onChange={onChange} />)
  fireEvent.click(screen.getByRole('combobox', { name: 'Repository' }))
  expect(rowOf('acme/billing').disabled).toBe(true)
  fireEvent.click(rowOf('acme/billing'))
  expect(onChange).not.toHaveBeenCalled()
  fireEvent.click(rowOf('acme/site'))
  expect(onChange).toHaveBeenCalledWith({ fullName: 'acme/site', url: 'https://github.com/acme/site', installationId: 0, accountId: 7, private: false, defaultBranch: 'main' })
})

it('hands a repository back with its installation when the plan includes private repositories', () => {
  const onChange = vi.fn()
  render(<RepositoryPicker value="" onChange={onChange} privateRepos={{ allowed: true, hint: 'Build plan', upgradeUrl: '/settings/billing' }} />)
  fireEvent.click(screen.getByRole('combobox', { name: 'Repository' }))
  fireEvent.click(rowOf('acme/billing'))
  expect(onChange).toHaveBeenCalledWith(expect.objectContaining({ fullName: 'acme/billing', installationId: 7, private: true }))
})

it('asks the gateway for what is typed, once the typing stops, and lists its answer', () => {
  vi.useFakeTimers()
  try {
    render(<RepositoryPicker value="" onChange={() => {}} privateRepos={{ allowed: true, hint: 'Build plan', upgradeUrl: '/settings/billing' }} />)
    fireEvent.click(screen.getByRole('combobox', { name: 'Repository' }))
    expect(screen.getAllByRole('option')).toHaveLength(2)
    asked.length = 0
    fireEvent.change(screen.getByLabelText('Search repositories'), { target: { value: 'bil' } })
    fireEvent.change(screen.getByLabelText('Search repositories'), { target: { value: 'bill' } })
    // Nothing is asked while the person is still typing.
    expect(asked.filter(Boolean)).toEqual([])
    // The rows on screen are the last answer, narrowed to what is typed: Enter never picks a stale row.
    expect(screen.getAllByRole('option').map((row) => row.textContent)).toEqual([expect.stringContaining('acme/billing')])
    act(() => void vi.advanceTimersByTime(300))
    expect(new Set(asked.filter(Boolean))).toEqual(new Set(['bill']))
    expect(screen.getAllByRole('option').map((row) => row.textContent)).toEqual([expect.stringContaining('acme/billing')])
    expect(screen.getByText(/1 repository found/)).toBeTruthy()
  } finally {
    vi.useRealTimers()
  }
})

it('says whether the chosen repository is private when it is not on the listed page', () => {
  render(<RepositoryPicker value="https://github.com/acme/billing" installationId={7} onChange={() => {}} />)
  expect(screen.getByRole('combobox', { name: 'Repository' }).textContent).toContain('Private')
})
