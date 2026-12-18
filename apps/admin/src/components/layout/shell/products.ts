import { Telescope, Route, FlaskConical, Bot, Box, Server, SquareFunction, Library, Settings, Rocket, type LucideIcon } from 'lucide-react'

/**
 * The admin console's products and their pages. The sidebar lists the
 * products; the open product's pages are the tabs at the top of the frame.
 * URLs are the same as before the redesign: Gateway takes Vault's pages,
 * Agents takes Studio, Channels and Voice, and Sandboxes takes Sites and
 * Storage.
 */

export type ProductId =
  | 'observability'
  | 'gateway'
  | 'evaluations'
  | 'agents'
  | 'hosting'
  | 'deployments'
  | 'sandboxes'
  | 'functions'
  | 'memory'
  | 'settings'

export type ProductPage = {
  label: string
  href: string
  icon: string
  /** A tier chip (Pro, Basic, EE) when the page needs another plan. */
  badge?: string
  /** Only this exact path, not its children. */
  exact?: boolean
  /** Keep page actions alongside the product tabs even on phones. */
  inlineActions?: boolean
  /** Lives in another app: links open it in a new tab instead of routing. */
  externalHref?: string
}

export type Product = {
  id: ProductId
  label: string
  Icon: LucideIcon
  pages: ProductPage[]
}

export type ProductFlags = {
  hostingRedesign?: boolean
  /** One Deployments product in place of Hosting, Sandboxes and Functions. */
  deploymentsNav?: boolean
  guardrails: boolean
  customDomain: boolean
  catalog: boolean
  canManageBilling: boolean
  /** Set on cloud-managed instances, where billing lives in the Cloud console. */
  cloudBillingUrl?: string
  badges: {
    metrics?: string
    alerts?: string
    evaluations?: string
    prompts?: string
    voice?: string
    sshKeys?: string
    team?: string
    auditLogs?: string
  }
}

export function buildProducts(f: ProductFlags): {
  products: Product[]
  settings: Product
} {
  const b = f.badges
  const products: Product[] = [
    {
      id: 'observability',
      label: 'Observability',
      Icon: Telescope,
      pages: [
        { label: 'Logs', href: '/observability/logs', icon: 'tabler:logs' },
        {
          label: 'Traces',
          href: '/observability/traces',
          icon: 'lucide:list-tree',
        },
        { label: 'Issues', href: '/observability/issues', inlineActions: true, icon: 'lucide:bug' },
        {
          label: 'Queries',
          href: '/observability/saved-queries',
          inlineActions: true,
          icon: 'lucide:bookmark',
        },
        {
          label: 'Metrics',
          href: '/observability/metrics',
          inlineActions: true,
          icon: 'solar:chart-square-broken',
          badge: b.metrics,
        },
        {
          label: 'Outcomes',
          href: '/observability/outcomes',
          inlineActions: true,
          icon: 'lucide:target',
          badge: b.metrics,
        },
        {
          label: 'Alerts',
          href: '/observability/alerts',
          inlineActions: true,
          icon: 'solar:bell-linear',
          badge: b.alerts,
        },
        {
          label: 'Sessions',
          href: '/observability/sessions',
          inlineActions: true,
          icon: 'lucide:messages-square',
        },
        { label: 'Users', href: '/observability/users', inlineActions: true, icon: 'lucide:users' },
      ],
    },
    {
      id: 'gateway',
      label: 'Gateway',
      Icon: Route,
      pages: [
        {
          label: 'Config',
          href: '/gateway/config',
          icon: 'solar:code-outline',
        },
        {
          label: 'Providers',
          href: '/vault/llm-providers',
          inlineActions: true,
          icon: 'hugeicons:ai-lock',
        },
        { label: 'API keys', href: '/vault/api-keys', icon: 'ph:key-bold' },
        { label: 'MCP', href: '/gateway/mcp', inlineActions: true, icon: 'octicon:mcp-16' },
        { label: 'A2A', href: '/gateway/a2a', inlineActions: true, icon: 'lucide:waypoints' },
        { label: 'Bots', href: '/gateway/bots', icon: 'lucide:bot' },
        ...(f.guardrails
          ? [
              {
                label: 'Guardrails',
                href: '/gateway/guardrails',
                icon: 'hugeicons:shield-02',
              },
            ]
          : []),
      ],
    },
    {
      id: 'evaluations',
      label: 'Evaluations',
      Icon: FlaskConical,
      pages: [
        { label: 'Evals', href: '/evaluations', icon: 'lucide:flask-conical', exact: true, inlineActions: true, badge: b.evaluations },
        { label: 'Playground', href: '/evaluations/playgrounds', icon: 'fluent:play-28-regular', inlineActions: true, badge: b.evaluations },
        { label: 'Prompts', href: '/evaluations/prompts-library', icon: 'solar:library-line-duotone', inlineActions: true, badge: b.prompts },
        { label: 'Datasets', href: '/evaluations/datasets', icon: 'lucide:database', badge: b.evaluations },
        { label: 'Scorers', href: '/evaluations/score-configs', icon: 'mynaui:hash-hexagon', inlineActions: true, badge: b.evaluations },
        { label: 'Review', href: '/evaluations/annotation-queues', icon: 'hugeicons:queue-02', inlineActions: true, badge: b.evaluations },
      ],
    },
    {
      id: 'agents',
      label: 'Agents',
      Icon: Bot,
      pages: [
        {
          label: 'Studio',
          href: '/deployments/studio',
          icon: 'solar:atom-broken',
        },
        {
          label: 'Agents',
          href: '/deployments/agents',
          inlineActions: true,
          icon: 'ri:apps-ai-line',
        },
        {
          label: 'Channels',
          href: '/deployments/channels',
          icon: 'lucide:message-square',
        },
        {
          label: 'Voice',
          href: '/deployments/voice',
          icon: 'lucide:mic',
          badge: b.voice,
        },
      ],
    },
    ...(f.deploymentsNav === true ? [DEPLOYMENTS] : f.hostingRedesign === true ? [{
      id: 'hosting' as const,
      label: 'Hosting',
      Icon: Server,
      pages: [{ label: 'Overview', href: '/hosting', icon: 'lucide:layout-grid', exact: true }],
    }] : []),
    ...(f.deploymentsNav === true ? [] : [{
      id: 'sandboxes' as const,
      label: 'Sandboxes',
      Icon: Box,
      pages: [
        {
          label: 'Sandboxes',
          href: '/deployments/sandboxes',
          inlineActions: true,
          icon: 'lucide:box',
        },
        { label: 'Sites', href: '/sites', inlineActions: true, icon: 'lucide:globe' },
        {
          label: 'Storage',
          href: '/storage/overview',
          inlineActions: true,
          icon: 'lucide:hard-drive',
        },
      ],
    },
    {
      id: 'functions' as const,
      label: 'Functions',
      Icon: SquareFunction,
      pages: [
        {
          label: 'Functions',
          href: '/deployments/functions',
          icon: 'hugeicons:function-square',
        },
      ],
    }]),
    {
      id: 'memory',
      label: 'Memory',
      Icon: Library,
      pages: [
        { label: 'Memory', href: '/deployments/memory', inlineActions: true, icon: 'lucide:brain' },
      ],
    },
  ]

  const settings: Product = {
    id: 'settings',
    label: 'Settings',
    Icon: Settings,
    pages: [
      {
        label: 'General',
        href: '/settings/general',
        icon: 'hugeicons:settings-03',
      },
      {
        label: 'Members',
        href: '/settings/members',
        inlineActions: true,
        icon: 'ph:users-bold',
        badge: b.team,
      },
      ...(f.canManageBilling
        ? [
            {
              label: 'Billing',
              href: '/settings/billing',
              inlineActions: true,
              icon: 'stash:billing-info-duotone',
              externalHref: f.cloudBillingUrl,
            },
          ]
        : []),
      {
        label: 'License',
        href: '/license/status-and-usage',
        inlineActions: true,
        icon: 'lucide:shield-check',
      },
      {
        label: 'SSH keys',
        href: '/settings/ssh-keys',
        inlineActions: true,
        icon: 'heroicons:key',
        badge: b.sshKeys,
      },
      ...(f.customDomain
        ? [{ label: 'Domain', href: '/settings/domain', icon: 'ph:globe' }]
        : []),
      {
        label: 'Integrations',
        href: '/settings/integrations',
        icon: 'ri:apps-line',
      },
      {
        label: 'Data policies',
        href: '/settings/gateway',
        icon: 'carbon:gateway-security',
      },
      ...(f.catalog
        ? [
            {
              label: 'Catalog',
              href: '/settings/catalog',
              icon: 'hugeicons:catalogue',
            },
          ]
        : []),
      {
        label: 'Events',
        href: '/settings/events',
        inlineActions: true,
        icon: 'solar:list-outline',
        badge: b.auditLogs,
      },
      { label: 'Profile', href: '/account/profile', icon: 'lucide:user' },
    ],
  }

  return { products, settings }
}

/**
 * Deployments: everything acme runs, as equal items. Live is the entry
 * page; the rest are today's pages. Pinned and Recent come later.
 */
const DEPLOYMENTS: Product = {
  id: 'deployments',
  label: 'Deployments',
  Icon: Rocket,
  pages: [
    { label: 'Live', href: '/deployments', icon: 'lucide:rocket', exact: true },
    { label: 'Projects', href: '/deployments/projects', icon: 'lucide:layout-grid' },
    { label: 'Sandboxes', href: '/deployments/sandboxes', inlineActions: true, icon: 'lucide:box' },
    { label: 'Functions', href: '/deployments/functions', icon: 'lucide:braces' },
    { label: 'Sites', href: '/sites', inlineActions: true, icon: 'lucide:globe' },
    { label: 'Storage', href: '/storage/overview', inlineActions: true, icon: 'lucide:folder-open' },
  ],
}

/** The nav count key of a Deployments page, if it has one. */
export const deploymentsCountKey: Record<string, 'projects' | 'sandboxes' | 'functions' | 'sites' | 'storage'> = {
  '/deployments/projects': 'projects',
  '/deployments/sandboxes': 'sandboxes',
  '/deployments/functions': 'functions',
  '/sites': 'sites',
  '/storage/overview': 'storage',
}

function strip(href: string) {
  return href.split('?')[0].replace(/\/$/, '')
}

/** Whether a page is the one shown, or the parent of the one shown. */
export function pageIsOn(page: ProductPage, pathname: string): boolean {
  const base = strip(page.href)
  const path = pathname.replace(/\/$/, '') || '/'
  if (page.exact) return path === base
  return path === base || path.startsWith(`${base}/`)
}

/**
 * Paths that belong to a product without being one of its tabs. The first
 * product present wins, so without Deployments every path keeps its owner.
 */
const PREFIX_OWNERS: Array<[string, ProductId, ProductId?]> = [
  ['/hosting', 'hosting', 'deployments'],
  ['/vault', 'gateway'],
  ['/evaluations', 'evaluations'],
  ['/storage', 'sandboxes', 'deployments'],
  ['/sites', 'sandboxes', 'deployments'],
  ['/deployments/sandboxes', 'sandboxes', 'deployments'],
  ['/deployments/functions', 'functions', 'deployments'],
  ['/deployments/projects', 'deployments', 'agents'],
  ['/deployments/memory', 'memory'],
  ['/deployments', 'agents'],
  ['/observability', 'observability'],
  ['/gateway', 'gateway'],
  ['/settings', 'settings'],
  ['/license', 'settings'],
  ['/account', 'settings'],
]

/** The product a path belongs to, or null (home, chat). */
export function productForPath(
  all: Product[],
  pathname: string,
): Product | null {
  let best: { product: Product; len: number } | null = null
  for (const product of all) {
    for (const page of product.pages) {
      if (pageIsOn(page, pathname)) {
        const len = strip(page.href).length
        if (!best || len > best.len) best = { product, len }
      }
    }
  }
  if (best) return best.product
  for (const [prefix, id, then] of PREFIX_OWNERS) {
    if (pathname === prefix || pathname.startsWith(`${prefix}/`))
      return all.find((p) => p.id === id) ?? (then ? all.find((p) => p.id === then) : undefined) ?? null
  }
  return null
}

// These top-level pages are reachable by URL without adding navigation tabs.
// Exact matching keeps the title and inline controls policy off detail pages.
const UNLISTED_PRODUCT_PAGES: ProductPage[] = [
  { label: 'Runs', href: '/evaluations/runs', inlineActions: true, icon: 'lucide:play-circle' },
  { label: 'Live traffic', href: '/evaluations/online-evals', inlineActions: true, icon: 'lucide:activity' },
  { label: 'Playground', href: '/evaluations/playground', exact: true, inlineActions: true, icon: 'lucide:play' },
]

/** The tab shown for a path: the longest page href that contains it. */
export function activePage(
  product: Product | null,
  pathname: string,
): ProductPage | null {
  if (!product) return null
  let best: ProductPage | null = null
  for (const page of product.pages) {
    if (
      pageIsOn(page, pathname) &&
      (!best || strip(page.href).length > strip(best.href).length)
    )
      best = page
  }
  return best ?? UNLISTED_PRODUCT_PAGES.find((page) => pageIsOn(page, pathname)) ?? null
}

/** Unlisted pages select their visible parent without changing feature gates. */
export function activeTab(product: Product | null, pathname: string): ProductPage | null {
  if (!product) return null
  const direct = product.pages.filter((page) => pageIsOn(page, pathname))
    .sort((a, b) => strip(b.href).length - strip(a.href).length)[0]
  if (direct) return direct
  const parents: Array<[string, string[]]> = [
    ['/gateway/guardrails', ['/gateway/config']],
    ['/settings/catalog', ['/settings/general']],
    ['/settings/domain', ['/settings/general']],
    ['/evaluations/prompt-partials', ['/evaluations/prompts-library']],
    ['/evaluations/playground', ['/evaluations/playgrounds']],
    ['/evaluations', ['/evaluations']],
  ]
  for (const [prefix, hrefs] of parents) {
    if (pathname === prefix || pathname.startsWith(`${prefix}/`)) {
      for (const href of hrefs) {
        const page = product.pages.find((page) => page.href === href)
        if (page) return page
      }
    }
  }
  return null
}

/** Studio's canvas pages, which collapse the sidebar and keep their own toolbar. */
export function isStudioEditor(pathname: string): boolean {
  return /^\/deployments\/studio\/(?!$).+/.test(pathname)
}

/** An agent's own pages, which carry the agent's tab bar. */
export function agentInPath(pathname: string): string | null {
  const m = pathname.match(/^\/deployments\/agents\/([^/]+)(?:\/|$)/)
  if (!m) return null
  const id = decodeURIComponent(m[1])
  // List-level pages under /deployments/agents that are not one agent.
  if (
    id === 'dashboard' ||
    id.startsWith('sessions.') ||
    id === 'sessions' ||
    id === 'openai-sessions'
  )
    return null
  return id
}

/**
 * One sandbox's pages: the tabs at the top of the frame while a sandbox is
 * open. `segment` is the path under the sandbox; a page with pages of its
 * own below it (a deployment, the new-deployment form) keeps its tab lit.
 */
export const sandboxPages = [
  { segment: '', label: 'Console' },
  { segment: 'deployments', label: 'Deployments', nested: true },
  { segment: 'automations', label: 'Automations' },
  { segment: 'activity', label: 'Activity' },
  { segment: 'logs', label: 'Logs' },
  { segment: 'network', label: 'Network' },
  { segment: 'settings', label: 'Settings' },
] as const satisfies readonly { segment: string; label: string; nested?: boolean }[]

/** The tabs of the sandbox at `pathname`, with the one that is open marked. */
export function sandboxTabs(sandboxId: string, pathname: string): { href: string; label: string; on: boolean }[] {
  const base = `/deployments/sandboxes/${encodeURIComponent(sandboxId)}`
  const here = pathname.replace(/\/$/, '')
  return sandboxPages.map((page) => {
    const href = page.segment ? `${base}/${page.segment}` : base
    const nested = 'nested' in page && page.nested
    return { href, label: page.label, on: here === href || (nested && here.startsWith(`${href}/`)) }
  })
}

export function sandboxInPath(pathname: string): string | null {
  const segment = pathname.match(/^\/deployments\/sandboxes\/([^/]+)/)?.[1]
  if (!segment) return null
  const id = decodeURIComponent(segment)
  return id === 'new' || id === 'start' ? null : id
}

/** The products the Deployments nav replaces: the first one starts the hold. */
const HELD = new Set<string>(['deployments', 'hosting', 'sandboxes', 'functions'])

/**
 * What fills the products' swap slot: the Deployments nav, the redesign's
 * Hosting row (with Sandboxes and Functions), or master's list without it.
 */
export type NavSlot = 'deployments' | 'hosting' | 'none'

/**
 * Where the product list stops drawing while the slot is not known
 * (undefined): the first product it would replace. Rows above it never
 * depend on the answer; rows from it on are held, then drawn once.
 */
export function holdFrom(products: Pick<Product, 'id'>[], slot: NavSlot | undefined): number | undefined {
  if (slot !== undefined) return undefined
  const i = products.findIndex((p) => HELD.has(p.id))
  return i >= 0 ? i : undefined
}

/** This browser's last confirmed slot answer; undefined if none. */
export function rememberedSlot(seen: string | null): NavSlot | undefined {
  return seen === '1' ? 'deployments' : seen === 'h' ? 'hosting' : seen === '0' ? 'none' : undefined
}

/** How a slot answer is kept; '1' and '0' are the values master stored. */
export function slotValue(slot: NavSlot): string {
  return slot === 'deployments' ? '1' : slot === 'hosting' ? 'h' : '0'
}
