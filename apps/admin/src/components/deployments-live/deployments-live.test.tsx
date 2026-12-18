// @vitest-environment jsdom
import type { ReactNode } from 'react'
import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { DeploymentCard, DeploymentsOverview } from '@/server/hosting-deployments'

const state = vi.hoisted(() => ({
  overview: undefined as undefined | { data?: DeploymentsOverview; isError?: boolean; refetch?: () => void },
  open: vi.fn(),
  ranges: [] as string[],
}))

vi.mock('@tanstack/react-router', () => ({
  Link: ({ to, children, className }: { to: string; children: ReactNode; className?: string }) => <a href={to} className={className}>{children}</a>,
}))
vi.mock('@/components/hosting/app-card', () => ({
  ReleaseImage: ({ icon }: { icon?: boolean }) => (icon ? <img alt="" data-icon /> : <img alt="" data-preview />),
}))
vi.mock('@/components/hosting/start-palette', () => ({ useStartPalette: () => ({ open: state.open, toggle: vi.fn(), dialog: null }) }))
vi.mock('@/components/hosting/start-github', () => ({
  useInstallations: () => ({ list: { data: [{ installationId: 7, accountLogin: 'acme' }] } }),
  useRepositories: () => ({ data: { repositories: [{ name: 'storefront', fullName: 'acme/storefront', language: 'TypeScript', private: false, defaultBranch: 'main' }] } }),
}))
vi.mock('@/components/hosting/use-projects', () => ({
  useProjectCapabilities: () => ({ data: { redesign: true, enabled: true, write: true, production: true, place: true, remove: true, feature: () => true } }),
}))
vi.mock('@/hooks/auth/use-my-access', () => ({ useMyAccess: () => ({ isSuccess: true, data: { enforced: false, unavailable: false, permissions: [] } }) }))
vi.mock('./use-deployments', () => ({
  useDeploymentsEntry: (range: string) => {
    state.ranges.push(range)
    return state.overview
  },
}))

const { Board, DeployCard, DeploymentsLive } = await import('./deployments-live')
const { grouped } = await import('./copy')

const now = new Date('2026-12-18T14:20:00Z')
const iso = (minutesAgo: number) => new Date(now.getTime() - minutesAgo * 60_000).toISOString()

function thing(kind: DeploymentCard['thing']['kind'], name: string, extra: Partial<DeploymentCard['thing']> = {}) {
  return { kind, id: name, name, ...extra }
}

const storefront: DeploymentCard = {
  group: 'needs_you', rule: 'failing', new: true, thing: thing('app', 'Storefront', { project: { id: 'p', slug: 'shop', name: 'shop' }, environment: 'Production', image: 'next' }),
  release: { id: 'r10', at: iso(42) }, since_release: { requests: 2140, failed: 38 }, last_hour: { requests: 1800, failed: 30 },
  preview_release: 'r10',
}
const helpCenter: DeploymentCard = {
  group: 'changed', rule: 'shipped', new: true, actor: 'Jonas', at: iso(195), release: { id: 'r22', at: iso(195) },
  thing: thing('app', 'help-center', { project: { id: 'p', slug: 'shop', name: 'shop' }, environment: 'Production' }),
  last_hour: { requests: 1320, failed: 0 }, preview_release: 'r22',
}
const docs: DeploymentCard = { group: 'changed', rule: 'published', at: iso(90), thing: thing('site', 'docs'), files: 40, bytes: 2_000_000 }
const orders: DeploymentCard = { group: 'quiet', status: 'ready', thing: thing('postgres', 'orders', { project: { id: 'p', slug: 'shop', name: 'shop' } }) }
const calm1: DeploymentCard = { group: 'quiet', asleep: true, status: 'stopped', thing: thing('sandbox', 'calm-seal', { image: 'ubuntu' }) }
const calm2: DeploymentCard = { group: 'quiet', asleep: true, status: 'stopped', thing: thing('sandbox', 'fond-fox', { image: 'ubuntu' }) }

const overview = (cards: DeploymentCard[]): DeploymentsOverview => ({ now: now.toISOString(), since: iso(1200), last_visit: iso(1200), cards })

afterEach(() => {
  cleanup()
  state.overview = undefined
  state.open.mockReset()
  state.ranges = []
})

function charts(root: HTMLElement) {
  return root.querySelectorAll('canvas, .recharts-wrapper, [class*="chart"], svg[role="img"], progress, [role="progressbar"]')
}

describe('Deployments cards', () => {
  it('tags New only on a Needs you card that is new since the last visit', () => {
    const { container } = render(<Board overview={overview([storefront, helpCenter, docs])} groups={grouped([storefront, helpCenter, docs])} now={now} />)
    const needs = screen.getByRole('region', { name: 'Needs you' })
    expect(within(needs).getByText('New')).toBeTruthy()
    const changed = screen.getByRole('region', { name: 'Changed since your last visit' })
    expect(within(changed).queryByText('New')).toBeNull()
    expect(charts(container)).toHaveLength(0)
  })

  it('shows the page preview beside the number on Needs you and a small one on Changed', () => {
    const { container } = render(<>
      <DeployCard card={storefront} now={now} />
      <DeployCard card={helpCenter} now={now} />
    </>)
    expect(container.querySelector('.dl-needs .dl-preview-face')).toBeTruthy()
    expect(container.querySelector('.dl-changed .dl-preview-thumb')).toBeTruthy()
    expect(screen.getByText('38 failed requests since ' + new Date(storefront.release!.at).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' }))).toBeTruthy()
    expect(screen.getByText('Failing').closest('.dl-chip')?.className).toContain('es-tone-bad')
  })

  it('lays one card across the row and two side by side', () => {
    const { container } = render(<Board overview={overview([storefront, helpCenter, docs])} groups={grouped([storefront, helpCenter, docs])} now={now} />)
    const grids = container.querySelectorAll('.dl-grid')
    expect(grids[0].className).toContain('dl-solo')
    expect(grids[1].className).toContain('dl-pair')
    // Only the lone card splits into two halves; its grid keeps one column.
    expect(grids[0].querySelector('.dl-card.dl-solo .dl-solo-l')).toBeTruthy()
    expect(grids[1].querySelector('.dl-card.dl-solo')).toBeNull()
  })

  it('names every quiet thing, sleeping ones last with "asleep", and folds them into one card as cards', () => {
    // The server sorts quiet cards by name, so a sleeping one can come first.
    const aard: DeploymentCard = { ...calm1, thing: thing('sandbox', 'aardvark', { image: 'ubuntu' }) }
    const cards = [aard, orders, calm1, calm2]
    render(<Board overview={overview(cards)} groups={grouped(cards)} now={now} />)
    const quiet = screen.getByRole('region', { name: 'Running quietly' })
    expect(within(quiet).queryAllByTestId('deploy-card')).toHaveLength(0)
    const names = within(quiet).getAllByRole('link')
    expect(names.map((a) => a.textContent)).toEqual(['orders', 'aardvarkasleep', 'calm-sealasleep', 'fond-foxasleep'])
    expect(names[1].getAttribute('href')).toBe('/deployments/sandboxes/aardvark')
    expect(within(names[0]).queryByText('asleep')).toBeNull()
    expect(within(names[3]).getByText('asleep').className).toContain('dl-meta')
    expect(within(quiet).getByText('4')).toBeTruthy()
    fireEvent.click(within(quiet).getByRole('button', { name: 'Show as cards' }))
    const shown = within(quiet).getAllByTestId('deploy-card')
    expect(shown).toHaveLength(2)
    expect(within(shown[1]).getByText('3 sandboxes asleep')).toBeTruthy()
    // As cards, the count follows the cards and the note says what is true.
    expect(within(quiet).getByText('2')).toBeTruthy()
    expect(within(quiet).getByText('No changes since your last visit.')).toBeTruthy()
  })

  it('says one sleeping sandbox in the singular, and a mix of kinds without a noun', () => {
    render(<Board overview={overview([orders, calm1])} groups={grouped([orders, calm1])} now={now} />)
    fireEvent.click(screen.getByRole('button', { name: 'Show as cards' }))
    expect(screen.getByText('1 sandbox asleep')).toBeTruthy()
    cleanup()
    const app: DeploymentCard = { group: 'quiet', asleep: true, status: 'stopped', thing: thing('app', 'blog') }
    render(<Board overview={overview([app, orders, calm1])} groups={grouped([app, orders, calm1])} now={now} />)
    const quiet = screen.getByRole('region', { name: 'Running quietly' })
    fireEvent.click(within(quiet).getByRole('button', { name: 'Show as cards' }))
    const fold = within(quiet).getAllByTestId('deploy-card')[1]
    expect(within(fold).getByText('2 asleep')).toBeTruthy()
    expect(within(fold).getAllByRole('link').map((a) => a.textContent)).toEqual(['blog', 'calm-seal'])
  })

  it('counts and titles by the range the gateway used', () => {
    const quietApp: DeploymentCard = { group: 'quiet', thing: thing('app', 'reports'), day: { requests: 2140, failed: 0 } }
    const first = { ...overview([docs, quietApp]), last_visit: null, window: '7d' as const }
    render(<Board overview={first} groups={grouped(first.cards)} now={now} />)
    expect(screen.getByRole('region', { name: 'Changed in the last 7 days' })).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Show as cards' }))
    expect(screen.getByText('2,140 requests in 7 days, no errors')).toBeTruthy()
    expect(screen.getByText('No changes in 7 days.')).toBeTruthy()
  })

  it('shows how many copies serve a failing release on the Needs you face', () => {
    const { container } = render(<DeployCard card={{ ...storefront, copies: 2 }} now={now} />)
    expect(within(container.querySelector('.dl-facts') as HTMLElement).getByText('2 copies')).toBeTruthy()
    cleanup()
    render(<DeployCard card={{ ...storefront, preview_release: undefined, copies: 1 }} now={now} />)
    expect(screen.getByText('1 copy')).toBeTruthy()
    cleanup()
    render(<DeployCard card={storefront} now={now} />)
    expect(screen.queryByText(/cop(y|ies)$/)).toBeNull()
  })

  it('marks an app with its own icon when its release stored one, else its framework', () => {
    const { container } = render(<DeployCard card={{ ...storefront, icon_release: 'r10' }} now={now} />)
    expect(container.querySelector('.dl-head [data-icon]')).toBeTruthy()
    cleanup()
    const plain = render(<DeployCard card={storefront} now={now} />)
    expect(plain.container.querySelector('.dl-head [data-icon]')).toBeNull()
  })
})

describe('Deployments entry page', () => {
  it('leads with what needs you and keeps one chart at most', () => {
    state.overview = { data: overview([storefront, helpCenter, docs, orders]) }
    const { container } = render(<DeploymentsLive />)
    expect(screen.getByRole('heading', { level: 1, name: 'Deployments' })).toBeTruthy()
    expect(screen.getByText('1 thing needs you.')).toBeTruthy()
    expect(screen.getByText(/2 changed since your last visit/)).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Deploy' })).toBeTruthy()
    expect(charts(container).length).toBeLessThanOrEqual(1)
    expect(container.textContent).not.toMatch(/Hosting|Mid[\s_-]*Fusion|\u2014/i)
  })

  it('changes the range for the whole page from one neutral control', () => {
    state.overview = { data: overview([storefront, helpCenter, docs, orders]) }
    render(<DeploymentsLive />)
    const range = screen.getByRole('group', { name: 'Time range' })
    const buttons = within(range).getAllByRole('button')
    expect(buttons.map((b) => b.textContent)).toEqual(['6 hours', '24 hours', '7 days'])
    expect(buttons.map((b) => b.getAttribute('aria-pressed'))).toEqual(['false', 'true', 'false'])
    expect(state.ranges.at(-1)).toBe('24h')
    fireEvent.click(buttons[2])
    expect(state.ranges.at(-1)).toBe('7d')
    expect(within(range).getByRole('button', { name: '7 days' }).getAttribute('aria-pressed')).toBe('true')
    expect(within(range).getByRole('button', { name: '7 days' }).className).toBe('dl-on')
  })

  it('shows no range control on an empty page', () => {
    state.overview = { data: overview([]) }
    render(<DeploymentsLive />)
    expect(screen.queryByRole('group', { name: 'Time range' })).toBeNull()
  })

  it('says a calm day plainly', () => {
    state.overview = { data: overview([helpCenter, docs, orders]) }
    render(<DeploymentsLive />)
    expect(screen.getByText(/^Nothing needs you\. Jonas shipped help-center and docs was published/)).toBeTruthy()
    expect(screen.queryByRole('region', { name: 'Needs you' })).toBeNull()
  })

  it('welcomes a newcomer with ways to start', () => {
    state.overview = { data: overview([]) }
    render(<DeploymentsLive />)
    expect(screen.getByText(/^Nothing is running yet\./)).toBeTruthy()
    expect(screen.getByText('storefront')).toBeTruthy()
    for (const kind of ['Sandbox', 'Database', 'Function', 'Site', 'Bucket']) expect(screen.getByText(kind)).toBeTruthy()
    fireEvent.click(screen.getByText('Bucket'))
    expect(state.open).toHaveBeenCalledWith({ kind: 'bucket' })
    // The repository row deploys that repository.
    const deploys = screen.getAllByRole('button', { name: 'Deploy' })
    fireEvent.click(deploys[deploys.length - 1])
    expect(state.open).toHaveBeenLastCalledWith(expect.objectContaining({ kind: 'configure', repo: expect.objectContaining({ fullName: 'acme/storefront', installationId: 7 }) }))
  })

  it('offers a retry when the cards cannot load', () => {
    const refetch = vi.fn()
    state.overview = { isError: true, refetch }
    render(<DeploymentsLive />)
    fireEvent.click(screen.getByRole('button', { name: /retry|try again/i }))
    expect(refetch).toHaveBeenCalled()
  })
})
