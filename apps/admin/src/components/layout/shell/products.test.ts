import { describe, expect, it } from 'vitest'
import {
  activePage,
  activeTab,
  agentInPath,
  sandboxInPath,
  buildProducts,
  isStudioEditor,
  productForPath,
} from './products'

const ALL_ON = {
  guardrails: true,
  promptsLibrary: true,
  customDomain: true,
  catalog: true,
  canManageBilling: true,
  badges: {},
}

/** Every page the old sidebar linked to. Each must still be a tab somewhere. */
const OLD_SIDEBAR_HREFS = [
  '/observability/logs',
  '/observability/traces',
  '/observability/saved-queries',
  '/observability/issues',
  '/observability/metrics',
  '/observability/outcomes',
  '/observability/alerts',
  '/observability/sessions',
  '/observability/users',
  '/gateway/config',
  '/gateway/mcp',
  '/gateway/a2a',
  '/gateway/bots',
  '/gateway/guardrails',
  '/evaluations',
  '/evaluations/playgrounds',
  '/evaluations/datasets',
  '/evaluations/runs',
  '/evaluations/annotation-queues',
  '/evaluations/score-configs',
  '/evaluations/online-evals',
  '/evaluations/prompts-library',
  '/vault/api-keys',
  '/vault/llm-providers',
  '/deployments/studio',
  '/deployments/agents',
  '/deployments/sandboxes',
  '/deployments/functions',
  '/sites',
  '/deployments/memory',
  '/deployments/channels',
  '/deployments/voice',
  '/license/status-and-usage',
  '/account/profile',
  '/storage/overview',
  '/settings/general',
  '/settings/ssh-keys',
  '/settings/billing',
  '/settings/domain',
  '/settings/members',
  '/settings/integrations',
  '/settings/gateway',
  '/settings/catalog',
  '/settings/events',
]

describe('admin products', () => {
  const { products, settings } = buildProducts(ALL_ON)
  const all = [...products, settings]

  it('keeps every page the old sidebar linked to', () => {
    const hrefs = new Set(all.flatMap((p) => p.pages.map((pg) => pg.href)))
    for (const href of OLD_SIDEBAR_HREFS) expect(hrefs, href).toContain(href)
  })

  it('finds the product and tab for nested pages', () => {
    expect(productForPath(all, '/vault/api-keys')?.id).toBe('gateway')
    expect(productForPath(all, '/vault/config')?.id).toBe('gateway')
    expect(productForPath(all, '/sites/my-site')?.id).toBe('sandboxes')
    expect(productForPath(all, '/deployments/sandboxes/abc')?.id).toBe(
      'sandboxes',
    )
    expect(productForPath(all, '/deployments/troopers')?.id).toBe('agents')
    expect(productForPath(all, '/license/status-and-usage')?.id).toBe(
      'settings',
    )
    expect(productForPath(all, '/chat')).toBeNull()
    expect(productForPath(all, '/')).toBeNull()
    const evals = productForPath(all, '/evaluations/runs/r1')
    expect(activePage(evals, '/evaluations/runs/r1')?.label).toBe('Runs')
    expect(activePage(evals, '/evaluations')?.label).toBe('Overview')
    expect(activePage(evals, '/evaluations/datasets')?.label).toBe('Datasets')
  })

  it('recognizes unlisted top-level pages without claiming their detail routes', () => {
    for (const path of ['/deployments/troopers', '/settings/team', '/vault/config', '/evaluations/playground']) {
      const product = productForPath(all, path)
      expect(activePage(product, path)).toMatchObject({ href: path, exact: true, inlineActions: true })
      expect(activePage(product, `${path}/detail`)).toBeNull()
    }
    const hidden = buildProducts({ ...ALL_ON, promptsLibrary: false })
    const product = productForPath([...hidden.products, hidden.settings], '/evaluations/prompts-library')
    expect(activePage(product, '/evaluations/prompts-library')).toMatchObject({ inlineActions: true })
  })

  it.each([
    ['/deployments/troopers', 'Agents'],
    ['/settings/team', 'Members'],
    ['/vault/config', 'Config'],
    ['/gateway/guardrails', 'Guardrails'],
    ['/settings/catalog', 'Catalog'],
    ['/settings/domain', 'Domain'],
    ['/evaluations/prompt-partials', 'Prompts'],
    ['/evaluations/prompts-library', 'Prompts'],
    ['/evaluations/playground', 'Playgrounds'],
  ])('selects the parent tab for %s', (path, label) => {
    expect(activeTab(productForPath(all, path), path)?.label).toBe(label)
    expect(activeTab(productForPath(all, path + '/detail'), path + '/detail')?.label).toBe(label)
  })

  it.each([
    ['/gateway/guardrails', 'Config'],
    ['/settings/catalog', 'General'],
    ['/settings/domain', 'General'],
    ['/evaluations/prompt-partials', 'Playgrounds'],
    ['/evaluations/prompts-library', 'Playgrounds'],
  ])('selects a visible parent for gated %s without exposing the tab', (path, label) => {
    const off = buildProducts({ ...ALL_ON, guardrails: false, catalog: false, customDomain: false, promptsLibrary: false })
    const visible = [...off.products, off.settings]
    const product = productForPath(visible, path)
    expect(product?.pages.some((page) => page.href === path)).toBe(false)
    expect(activeTab(product, path)?.label).toBe(label)
  })

  it('drops gated pages when their feature is off', () => {
    const off = buildProducts({
      ...ALL_ON,
      guardrails: false,
      canManageBilling: false,
    })
    const hrefs = [...off.products, off.settings].flatMap((p) =>
      p.pages.map((pg) => pg.href),
    )
    expect(hrefs).not.toContain('/gateway/guardrails')
    expect(hrefs).not.toContain('/settings/billing')
  })

  it('knows Studio canvases and agent pages', () => {
    expect(isStudioEditor('/deployments/studio/new')).toBe(true)
    expect(isStudioEditor('/deployments/studio/wf_1')).toBe(true)
    expect(isStudioEditor('/deployments/studio')).toBe(false)
    expect(agentInPath('/deployments/agents/a1/chat')).toBe('a1')
    expect(agentInPath('/deployments/agents')).toBeNull()
    expect(agentInPath('/deployments/agents/sessions/s1')).toBeNull()
  })
})

describe('sandbox detail navigation', () => {
  it('shows the frame on detail pages, including encoded ids and child routes', () => {
    expect(sandboxInPath('/deployments/sandboxes/a%20b/network')).toBe('a b')
    expect(sandboxInPath('/deployments/sandboxes/abc')).toBe('abc')
  })
  it.each(['', '/', '/new', '/start'])('keeps the list and create frame for %s', (suffix) => {
    expect(sandboxInPath('/deployments/sandboxes' + suffix)).toBeNull()
  })
})
