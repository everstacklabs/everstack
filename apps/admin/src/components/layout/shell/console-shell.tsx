import { useTabControlsFit } from './use-tab-controls-fit'
/**
 * The admin console's shell, matched to the cloud console: a slim top bar
 * (sidebar toggle, the organization, where you are, help and the account
 * menu), the sidebar on the ground colour, and the page in a raised frame
 * whose header is the open product's tabs. Pages can place their controls
 * alongside the tabs or claim a separate toolbar.
 */
import {
  Fragment,
  useContext,
  useEffect,
  useRef,
  useState,
  type CSSProperties,
  type PropsWithChildren,
  type ReactNode,
  type RefObject,
} from 'react'
import { Link } from '@tanstack/react-router'
import { ui, useMediaQuery } from '@everstack/ui'
import { useSlidingEdges, SLIDING_MARK } from '@everstack/ui/hooks'
import { Menu, X } from 'lucide-react'
import { Iconify } from '@everstack/ui/icons'
import { cn } from '@/lib/utils'
import { EverstackLogo } from '@/components/brand/everstack-logo'
import { useSession } from '@/hooks/auth'
import { useAnnotationQueues } from '@/hooks/evaluations/use-annotations'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { QueueStatus } from '@/server/annotations'
import { useLicenseStatus } from '@/hooks/license/use-license-status'
import { useTrialStatus } from '@/hooks/license/use-trial-status'
import { useSidebarStore } from '@/stores/sidebar-store'
import { useAgent, useAgents } from '@/hooks/deployments/use-agents'
import { useActiveDeploymentAgentIds } from '@/hooks/deployments/use-agent-deployments'
import { AgentLifecycleMode } from '@/server/agents'
import { TopbarActions } from '../topbar/topbar-actions'
import { PageToolbarProvider, usePageToolbarSlot } from './page-toolbar'
import {
  PageTabsTrailingProvider,
  usePageTabsTrailingSlot,
} from './page-tabs-trailing'
import { UserMenu } from '../sidebar/user-menu'
import { HelpMenu } from '../sidebar/help-menu'
import { ExpandedSidebar, RailSidebar } from './sidebar'
import { RecentRecorder } from '@/components/deployments-live/places'
import { useDeploymentsNav } from '@/lib/hosting-redesign'
import { HostingScope, useHostingInfo, useScopeCrumbs, type ScopeCrumb } from './hosting-scope'
import { BAR_TRIGGER, BarSwitcher, MENU_ITEM, NavigationAction, NavigationOpener } from './bar-menu'
import { AskPalette } from './ask-palette'
import { SidebarResizer } from './sidebar-resizer'
import { useConsoleNav, type ConsoleNav } from './use-console-nav'
import { useActiveTabVisible } from './use-active-tab-visible'
import { PanelFrame } from './floating-panel'
import { SandboxSwitcherTarget } from '@/components/deployments/sandbox/sandbox-switcher'
import { sandboxTabs } from './products'
import { replayMask } from '@/lib/replay-privacy'
import { useDeploymentsNavCounts } from '@/components/deployments-live/use-deployments'
import { deploymentsPageCount, NavCount, type PageCount } from './deployments-counts'
import type { DeploymentsNavCounts } from '@/server/hosting-deployments'

const {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} = ui

function Slash({ className }: { className?: string }) {
  return (
    <span className={cn('select-none text-brand-main-500', className)}>/</span>
  )
}

/* ── Top bar ────────────────────────────────────────────────────────────── */

function editionLabel(license: ReturnType<typeof useLicenseStatus>['data']) {
  const edition = license?.gateway?.edition
  const tier = license?.license?.tier
  if (edition === 'ce') return 'Community Edition'
  if (edition === 'dev') return 'Development build'
  if (tier)
    return `${tier.charAt(0).toUpperCase()}${tier.slice(1).toLowerCase()} plan`
  return 'Enterprise Edition'
}

/** The one organization: its edition, plan usage and settings. Admin has no other org to switch to. */
function OrgMenu({ nav }: { nav: ConsoleNav }) {
  const { data: session } = useSession()
  const { data: license } = useLicenseStatus()
  const { data: trial } = useTrialStatus()
  const name = session?.user?.organizations?.[0]?.name || 'Everstack'
  const trialActive = trial?.mode === 'trial' && trial.active === true
  const used = trialActive
    ? Number(trial.tokensUsed ?? 0n)
    : (license?.usage?.total_tokens ?? 0)
  const limit = trialActive
    ? Number(trial.tokenLimit ?? 0n)
    : (license?.license?.usage_limits?.find((l) => l.type === 'TOKENS')
        ?.limit ?? 0)
  const freePlan =
    trialActive ||
    (license?.license?.active === true && license.license.is_paid === false)
  const pct = limit > 0 ? Math.min(100, (used / limit) * 100) : 0
  const settingsPages = nav.settings.pages.filter((p) =>
    [
      '/settings/general',
      '/settings/members',
      '/settings/billing',
      '/license/status-and-usage',
    ].includes(p.href),
  )
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <BarSwitcher {...replayMask}>{name}</BarSwitcher>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" sideOffset={6} className="w-64 p-1.5">
        <DropdownMenuLabel className="px-2 pb-2 pt-1.5 font-normal">
          <span className="block truncate text-sm font-medium text-brand-main-50">
            {name}
          </span>
          <span className="block truncate text-xs text-brand-main-400">
            {editionLabel(license)}
          </span>
          {freePlan && limit > 0 && (
            <span className="mt-2 block">
              <span className="flex justify-between text-xs text-brand-main-400">
                <span>Tokens</span>
                <span className="font-mono">
                  {Intl.NumberFormat('en', { notation: 'compact' }).format(
                    used,
                  )}{' '}
                  of{' '}
                  {Intl.NumberFormat('en', { notation: 'compact' }).format(
                    limit,
                  )}
                </span>
              </span>
              <span className="mt-1 block h-1 overflow-hidden rounded-full bg-[var(--es-press)]">
                <span
                  className={cn(
                    'block h-full rounded-full',
                    pct >= 80
                      ? 'bg-[var(--es-warn)]'
                      : 'bg-brand-main-200',
                  )}
                  style={{ width: `${pct}%` }}
                />
              </span>
            </span>
          )}
        </DropdownMenuLabel>
        <DropdownMenuSeparator className="my-1 bg-[var(--es-edge)]" />
        {settingsPages.map((p) => (
          <DropdownMenuItem key={p.href} asChild className={MENU_ITEM}>
            <Link to={p.href as never}>
              <Iconify.Icon
                icon={p.icon}
                className="size-4 text-brand-main-400"
              />
              {p.label}
            </Link>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** An agent's pages, in tab order. Settings exists only for persistent agents. */
const AGENT_TABS = [
  { seg: 'chat', label: 'Chat' },
  { seg: 'overview', label: 'Overview' },
  { seg: 'settings', label: 'Settings', persistentOnly: true },
  { seg: 'memory', label: 'Memory' },
  { seg: 'automations', label: 'Automations' },
  { seg: 'api', label: 'API' },
  { seg: 'a2a', label: 'A2A' },
] as const

/** Which agent tab the path is on, or null below one (e.g. a session). */
function agentTabInPath(pathname: string, agentId: string) {
  const rest = pathname
    .replace(/\/$/, '')
    .slice(`/deployments/agents/${encodeURIComponent(agentId)}`.length)
  const seg = rest.split('/').filter(Boolean)[0] ?? 'chat'
  return AGENT_TABS.some((t) => t.seg === seg) ? seg : null
}

function agentDot(on: boolean) {
  return on
    ? 'bg-[var(--es-ok)]'
    : 'shadow-[inset_0_0_0_1.5px_var(--color-brand-main-400)]'
}

/** The open agent, named in the top bar with a switcher, like an instance in cloud. */
function AgentSwitcher({ nav, agentId }: { nav: ConsoleNav; agentId: string }) {
  const { data: agent } = useAgent(agentId)
  const { data: agents } = useAgents()
  const deployed = useActiveDeploymentAgentIds()
  const live = (id: string, enabled?: boolean) =>
    enabled !== false && deployed.has(id)
  // Switching keeps you on the same tab of the other agent.
  const seg = agentTabInPath(nav.pathname, agentId) ?? 'chat'
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          className={cn(BAR_TRIGGER, 'gap-1.5')}
          {...replayMask}
        >
          <span
            aria-hidden
            className={cn(
              'size-2 shrink-0 rounded-full',
              agentDot(live(agentId, agent?.enabled)),
            )}
          />
          <span className="max-w-48 truncate">{agent?.name || 'Agent'}</span>
          <Iconify.Icon icon="lucide:chevrons-up-down" className="size-3.5 shrink-0 text-brand-main-400" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start" sideOffset={6} className="w-64 p-1.5">
        <DropdownMenuLabel className="px-2 pb-1 pt-1.5 text-xs font-normal text-brand-main-400">
          Agents
        </DropdownMenuLabel>
        <div className="max-h-72 overflow-y-auto" {...replayMask}>
          {(agents ?? []).map((a) => (
            <DropdownMenuItem key={a.id} asChild className={MENU_ITEM}>
              <Link
                to={
                  `/deployments/agents/${a.id}/${seg === 'settings' ? 'overview' : seg}` as never
                }
              >
                <span
                  aria-hidden
                  className={cn(
                    'size-2 shrink-0 rounded-full',
                    agentDot(live(a.id, a.enabled)),
                  )}
                />
                <span className="min-w-0 flex-1 truncate">
                  {a.name || 'Untitled agent'}
                </span>
                {a.id === agentId && (
                  <Iconify.Icon
                    icon="lucide:check"
                    className="size-4 text-brand-main-50"
                  />
                )}
              </Link>
            </DropdownMenuItem>
          ))}
        </div>
        <DropdownMenuSeparator className="my-1 bg-[var(--es-edge)]" />
        <DropdownMenuItem asChild className={MENU_ITEM}>
          <Link to="/deployments/agents">
            <Iconify.Icon
              icon="lucide:list"
              className="size-4 text-brand-main-400"
            />
            All agents
          </Link>
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/**
 * The product or agent you're in. Beside the open sidebar it starts on the
 * frame's edge, so its name lines up with the tabs below; the slash sits in
 * the gutter between the two.
 */
function WhereYouAre({ nav }: { nav: ConsoleNav }) {
  const label = nav.inChat ? 'Chat' : nav.current?.label
  if (!nav.agentId && !label) return null
  const to = nav.inChat ? '/chat' : nav.current?.pages[0].href
  return (
    <span className="ml-2 flex min-w-0 items-center gap-2 max-md:hidden">
      <Slash />
      {nav.agentId ? (
        <AgentSwitcher nav={nav} agentId={nav.agentId} />
      ) : (
        <Link to={to as never} className={BAR_TRIGGER}>
          <span className="truncate">{label}</span>
        </Link>
      )}
    </span>
  )
}

/** The standard product crumb is hidden on phones. Keep the project
 * switchers available in the navigation drawer at that size. */
function ProjectCrumbs({ drawer = false }: { drawer?: boolean }) {
  const info = useHostingInfo()
  const crumbs = useScopeCrumbs()
  if (!info?.project && !info?.pendingProject) return crumbs?.length ? <ScopeCrumbs crumbs={crumbs} drawer={drawer} /> : null
  return (
    <div className={cn('flex min-w-0 items-center gap-2', drawer ? 'flex-wrap px-2.5 pb-1 md:hidden' : 'ml-2 max-md:hidden')} {...replayMask}>
      {!drawer && <Slash />}
      {info.switcher}
      <Slash />
      {info.environmentSwitcher}
      {info.crumb && (
        <>
          <Slash className={drawer ? 'hidden' : undefined} />
          <span className={cn('flex min-w-0 items-center gap-2 px-1.5 text-sm font-medium text-brand-main-50', drawer && 'basis-full')}>
            {info.crumbMark}
            <span className="truncate">{info.crumb}</span>
          </span>
        </>
      )}
    </div>
  )
}

/** A scoped Deployments page: its project, environment and thing, each a link or a switcher, and the last plain. */
function ScopeCrumbs({ crumbs, drawer }: { crumbs: ScopeCrumb[]; drawer: boolean }) {
  const run = useContext(NavigationAction)
  return (
    <div className={cn('flex min-w-0 items-center gap-2', drawer ? 'flex-wrap px-2.5 pb-1 md:hidden' : 'ml-2 max-md:hidden')} {...replayMask}>
      {crumbs.map((crumb, i) => (
        <Fragment key={i}>
          {(i > 0 || !drawer) && <Slash />}
          {crumb.switcher ?? (i === crumbs.length - 1
            ? <span className="flex min-w-0 items-center gap-2 px-1.5 text-sm font-medium text-brand-main-50">{crumb.mark}<span className="truncate">{crumb.label}</span></span>
            : <Link to={crumb.to as never} className={BAR_TRIGGER} onClick={() => run()}>{crumb.mark}<span className="truncate">{crumb.label}</span></Link>)}
        </Fragment>
      ))}
    </div>
  )
}

function TopBar({
  nav,
  collapsed,
  switcherRef,
  openerRef,
}: {
  nav: ConsoleNav
  collapsed: boolean
  switcherRef: (node: HTMLElement | null) => void
  openerRef?: RefObject<HTMLButtonElement | null>
}) {
  const { isDesktop } = useMediaQuery()
  const isMobile = !isDesktop
  // Cloud's bar: logo / organization / page, with the logo centred on the
  // sidebar's icons (the rail's when collapsed). ⌘\ collapses the sidebar.
  return (
    <header
      className={cn(
        'flex h-(--es-shell-topbar-height) shrink-0 items-center pr-2.5 md:pr-2',
        !isMobile && collapsed ? 'pl-3' : 'pl-2.5',
      )}
    >
      <div className={cn("flex min-w-0 items-center gap-2", nav.sandboxId && "max-md:shrink-0")}>
        {isMobile && (
          <ui.SheetTrigger asChild>
            <button
              ref={openerRef}
              type="button"
              aria-label="Open navigation"
              className="grid size-9 shrink-0 place-items-center rounded-md text-brand-main-400 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
            >
              <Menu aria-hidden className="size-4.5" />
            </button>
          </ui.SheetTrigger>
        )}
        <Link
          to="/"
          aria-label="Home"
          className="mr-1 grid size-8 shrink-0 place-items-center"
        >
          <EverstackLogo size="sm" />
        </Link>
        <Slash />
        <span className={cn("flex min-w-0", nav.sandboxId && "max-md:hidden")}>
          <OrgMenu nav={nav} />
        </span>
      </div>
      {nav.sandboxId ? (
        <div className="flex min-w-0 flex-1 items-center gap-2 md:ml-2">
          <Slash className="max-md:hidden" /><div ref={switcherRef} className="flex min-w-0 max-w-full" />
        </div>
      ) : <WhereYouAre nav={nav} />}
      {hostingScoped(nav) && <ProjectCrumbs />}
      <div className="ml-auto flex shrink-0 items-center gap-1.5">
        <HelpMenu />
        <UserMenu />
      </div>
    </header>
  )
}

/**
 * Pages that run inside the Hosting scope: the Hosting product, or under
 * Deployments its project list and project pages.
 */
function hostingScoped(nav: ConsoleNav) {
  if (nav.current?.id === 'hosting') return true
  return nav.current?.id === 'deployments' && /^\/(?:hosting|deployments\/projects)(?:\/|$)/.test(nav.pathname)
}

/* ── Frame ──────────────────────────────────────────────────────────────── */

function TabIndicator({
  navRef,
  watch,
}: {
  navRef: RefObject<HTMLElement | null>
  watch: string
}) {
  const style = useSlidingEdges(navRef, '[data-tab-on]', watch)
  if (!style) return null
  return (
    <span
      aria-hidden
      className={cn(
        SLIDING_MARK,
        'bottom-0 h-0.5 rounded-full bg-brand-main-50',
      )}
      style={style}
    />
  )
}

type FrameTab = { href: string; label: string; badge?: string; count?: PageCount; on: boolean; externalHref?: string }

/** The frame's header: underline tabs, with page actions at the right. */
function FrameTabs({
  tabs,
  watch,
  trailing,
  compact = false,
  className,
}: {
  compact?: boolean
  tabs: FrameTab[]
  watch: string
  trailing?: ReactNode
  className?: string
}) {
  const ref = useRef<HTMLElement>(null)
  useActiveTabVisible(ref, watch)
  useTabControlsFit(ref, watch)
  return (
    <div className={cn('es-frame-tabs relative z-10 flex shrink-0 items-center gap-x-4 px-4 es-rule-b max-lg:flex-wrap max-lg:gap-x-2 max-sm:px-3', className)}>
      <nav
        ref={ref}
        aria-label="Pages"
        className={cn(
          'relative flex min-w-[min(100%,var(--active-tab-width,0px))] flex-1 items-end gap-5 overflow-x-auto overscroll-x-contain scrollbar-hide max-lg:basis-[42%] max-lg:gap-3',
          compact && 'max-xl:gap-3',
        )}
      >
        {tabs.map((tab) => {
          const cls = cn(
            'relative flex shrink-0 items-center gap-1.5 whitespace-nowrap pb-3 pt-3.5 text-sm font-medium outline-none transition-colors focus-visible:text-brand-main-50',
            tab.on
              ? 'text-brand-main-50'
              : 'text-brand-main-300 hover:text-brand-main-50 light:text-brand-main-450',
          )
          const body = (
            <>
              {tab.label}
              {tab.badge && (
                <span className="rounded-sm bg-[var(--es-press)] px-1.5 text-xs leading-5 font-medium text-brand-main-400">
                  {tab.badge}
                </span>
              )}
              {/* In a tab the number sits by its label, not in a right-aligned column. */}
              <NavCount count={tab.count} className="min-w-0 text-left" />
            </>
          )
          // A page that lives in another app opens there, in a new tab.
          if (tab.externalHref) {
            return (
              <a key={tab.href} href={tab.externalHref} target="_blank" rel="noreferrer" className={cls}>
                {body}
                <Iconify.Icon icon="lucide:arrow-up-right" aria-hidden className="size-3.5 text-brand-main-400" />
                <span className="sr-only">(opens in a new tab)</span>
              </a>
            )
          }
          return (
            <Link
              key={tab.href}
              to={tab.href as never}
              aria-current={tab.on ? 'page' : undefined}
              activeOptions={{ exact: true }}
              data-tab-on={tab.on || undefined}
              className={cls}
            >
              {body}
            </Link>
          )
        })}
        <TabIndicator navRef={ref} watch={watch} />
      </nav>
      {trailing}
    </div>
  )
}

type ProductTabsProps = {
  nav: ConsoleNav
  /** Mounts the PageTabsTrailing slot at the right of the tabs. */
  trailingRef?: (node: HTMLElement | null) => void
  className?: string
}

/** Deployments' tabs carry the same counts as its sidebar items. */
function DeploymentsTabs(props: ProductTabsProps) {
  const counts = useDeploymentsNavCounts()
  return <ProductTabs {...props} counts={counts.data} />
}

function ProductTabs({
  nav,
  trailingRef,
  className,
  counts: deployments,
}: ProductTabsProps & { counts?: DeploymentsNavCounts }) {
  const inline = nav.page?.inlineActions && nav.pathname.replace(/\/$/, '') === nav.page.href
  const { isBlocked } = useFeatureGate(FeatureKey.EVALUATIONS)
  const showReviews = !isBlocked && nav.current?.id === 'evaluations' &&
    nav.current.pages.some((page) => page.href === '/evaluations/annotation-queues')
  const { data: queues } = useAnnotationQueues(showReviews)
  const pending = showReviews && queues?.reduce(
    (n, q) => n + (q.status === QueueStatus.ACTIVE ? q.itemsPending + q.itemsInProgress : 0), 0,
  )
  const tabs = nav.current!.pages.map((page) => ({
    href: page.href,
    label: page.label,
    badge: page.href === '/evaluations/annotation-queues' && pending ? String(pending) : page.badge,
    count: deployments && deploymentsPageCount(page.href, deployments),
    on: nav.tab?.href === page.href,
    externalHref: page.externalHref,
  }))
  return (
    <FrameTabs
      tabs={tabs}
      className={className}
      compact={inline}
      watch={`${nav.pathname}|${nav.page?.href ?? ''}`}
      trailing={
        trailingRef && (
          <div
            ref={trailingRef}
            className="ml-auto flex min-w-0 max-w-full items-center justify-end gap-1.5 py-1.5 empty:hidden [&>div]:min-w-0"
          />
        )
      }
    />
  )
}

/** An open agent's pages as the frame's tabs; the page's own actions (Edit) sit at the right. */
function AgentTabs({
  nav,
  agentId,
  trailingRef,
}: {
  nav: ConsoleNav
  agentId: string
  /** Mounts the PageTabsTrailing slot at the right of the tabs. */
  trailingRef?: (node: HTMLElement | null) => void
}) {
  const { data: agent } = useAgent(agentId)
  const persistent = agent?.lifecycleMode === AgentLifecycleMode.PERSISTENT
  const current = agentTabInPath(nav.pathname, agentId)
  const base = `/deployments/agents/${encodeURIComponent(agentId)}`
  const tabs = AGENT_TABS.filter(
    (t) => !('persistentOnly' in t) || persistent,
  ).map((t) => ({
    href: `${base}/${t.seg}`,
    label: t.label,
    on: current === t.seg,
  }))
  return (
    <FrameTabs
      tabs={tabs}
      watch={nav.pathname}
      trailing={
        <>
          <div ref={trailingRef} className="ml-auto flex min-w-0 max-w-full items-center gap-1.5 py-1.5 empty:hidden" />
          <TopbarActions hideTitle rowClassName="ml-auto w-auto min-w-0 max-w-full py-1.5" />
        </>
      }
    />
  )
}

/* ── Shell ──────────────────────────────────────────────────────────────── */

export function ConsoleShell({ children }: PropsWithChildren) {
  const nav = useConsoleNav()
  const deploymentsNav = useDeploymentsNav()
  const [frame, setFrame] = useState<HTMLDivElement | null>(null)
  const { isDesktop } = useMediaQuery()
  const hosting = hostingScoped(nav)
  // The Deployments entry draws its own header; on a wide screen the
  // sidebar lists its pages, so it has no tabs there.
  const live = nav.current?.id === 'deployments' && nav.tab?.href === '/deployments'
  const isMobile = !isDesktop
  const saved = useSidebarStore((s) => s.collapsed)
  const setSavedCollapsed = useSidebarStore((s) => s.setCollapsed)
  const sidebarWidth = useSidebarStore((s) => s.width)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const drawerAction = useRef<(() => void) | undefined>(undefined)
  const opener = useRef<HTMLButtonElement>(null)
  const [askOpen, setAskOpen] = useState(false)
  const openAsk = () => {
    setDrawerOpen(false)
    setAskOpen(true)
  }
  // Studio canvases collapse on their own. Expanding one there lasts until
  // you leave the page, and never changes the saved choice.
  const [studioExpanded, setStudioExpanded] = useState(false)
  useEffect(() => setStudioExpanded(false), [nav.pathname])
  const collapsed = nav.studioEditor ? !studioExpanded : saved
  const setCollapsed = (next: boolean) =>
    nav.studioEditor ? setStudioExpanded(!next) : setSavedCollapsed(next)
  const toggleCollapse = () => setCollapsed(!collapsed)

  useEffect(() => setDrawerOpen(false), [nav.pathname, isMobile])

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (hosting && e.defaultPrevented) return
      if (e.target instanceof Element && e.target.closest('.xterm')) return
      if (!(e.metaKey || e.ctrlKey) || e.altKey || e.shiftKey) return
      if (e.key === 'k' || e.key === 'K') {
        e.preventDefault()
        setAskOpen((o) => !o)
      } else if (e.key === '\\') {
        e.preventDefault()
        if (isMobile) setDrawerOpen((open) => !open)
        else toggleCollapse()
      }
    }
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  })

  const [switcherTarget, setSwitcherTarget] = useState<HTMLElement | null>(null)
  const showTabs =
    !!nav.current && !hosting && !nav.sandboxId && !nav.agentId && !nav.studioEditor && !nav.isHome
  // On an agent the actions sit at the right of its tabs instead.
  const showActions = !hosting && !live && !nav.sandboxId && !nav.studioEditor && !nav.isHome && !nav.agentId
  // The tab says which page this is; the actions row keeps its title only
  // on pages below a tab (a run, an issue) and on pages without tabs.
  const hideTitle =
    showTabs && !!nav.page && nav.pathname.replace(/\/$/, '') === nav.page.href
  const toolbar = usePageToolbarSlot(showActions)
  const tabsTrailing = usePageTabsTrailingSlot(showTabs || !!nav.sandboxId || !!nav.agentId)

  const shell = (
    <div ref={setFrame} className="relative flex h-dvh flex-col overflow-hidden bg-brand-main-950 light:bg-brand-main-900">
      {/* Recent in the sidebar: opening a thing's page records it, drawer or not. */}
      {deploymentsNav && <RecentRecorder pathname={nav.pathname} />}
      <ui.Sheet open={drawerOpen && isMobile} onOpenChange={setDrawerOpen}>
        <TopBar nav={nav} switcherRef={setSwitcherTarget} collapsed={collapsed} openerRef={opener} />
        {isMobile && (
          <ui.SheetContent
            side="left"
            aria-describedby={undefined}
            className="w-[min(20rem,85vw)] gap-0 border-[var(--es-edge)] bg-brand-main-950 pt-2 shadow-[var(--es-shadow-floating)] data-[state=closed]:duration-150 data-[state=open]:duration-200 motion-reduce:animate-none light:bg-brand-main-900"
            overlayClassName="bg-black/40 backdrop-blur-sm motion-reduce:animate-none"
            onCloseAutoFocus={(event) => {
              const action = drawerAction.current
              drawerAction.current = undefined
              if (askOpen || action) event.preventDefault()
              action?.()
            }}
          >
            <ui.SheetTitle className="sr-only">Navigation</ui.SheetTitle>
            <div className="flex h-12 shrink-0 items-center gap-2 px-3">
              <EverstackLogo size="sm" />
              <button
                type="button"
                aria-label="Close navigation"
                onClick={() => setDrawerOpen(false)}
                className="ml-auto grid size-10 place-items-center rounded-md text-brand-main-400 hover:bg-[var(--es-hover)]"
              >
                <X aria-hidden className="size-5" />
              </button>
            </div>
            <NavigationAction.Provider value={(action) => {
              drawerAction.current = action
              setDrawerOpen(false)
            }}>
              {hosting && <ProjectCrumbs drawer />}
              <div className="min-h-0 flex-1">
                <ExpandedSidebar
                  nav={nav}
                  touch
                  onAsk={openAsk}
                  onNavigate={() => setDrawerOpen(false)}
                />
              </div>
            </NavigationAction.Provider>
          </ui.SheetContent>
        )}
      </ui.Sheet>
      <div className="flex min-h-0 flex-1">
        {!isMobile && (
          <aside
            className="relative flex shrink-0"
            style={{ '--es-sidebar-w': `${sidebarWidth}px` } as CSSProperties}
          >
            {collapsed ? (
              <RailSidebar nav={nav} onAsk={openAsk} />
            ) : (
              <ExpandedSidebar nav={nav} onAsk={openAsk} />
            )}
            <SidebarResizer collapsed={collapsed} onCollapsedChange={setCollapsed} />
          </aside>
        )}
        <div className="flex min-w-0 flex-1 flex-col lg:pb-2 lg:pr-2">
          <div className="es-raised relative flex min-h-0 flex-1 flex-col overflow-hidden lg:rounded-xl" data-hosting-content={hosting || live ? '' : undefined}>
            <PanelFrame.Provider value={nav.pathname.startsWith('/observability/') ? frame : null}>
              {nav.sandboxId && (
                <FrameTabs compact watch={nav.pathname} tabs={sandboxTabs(nav.sandboxId, nav.pathname)} trailing={<div ref={tabsTrailing.setTarget} className="ml-auto max-w-full py-1.5 empty:hidden" />} />
              )}
              {showTabs && (
                nav.current?.id === 'deployments'
                  ? <DeploymentsTabs nav={nav} trailingRef={live ? undefined : tabsTrailing.setTarget} className={live ? 'lg:hidden' : undefined} />
                  : <ProductTabs nav={nav} trailingRef={tabsTrailing.setTarget} />
              )}
              {nav.agentId && !nav.studioEditor && (
                <AgentTabs nav={nav} agentId={nav.agentId} trailingRef={tabsTrailing.setTarget} />
              )}
              {showActions && (
                <TopbarActions
                  hideTitle={hideTitle}
                  toolbarRef={toolbar.setTarget}
                  toolbarClaimed={toolbar.claimed}
                  rowClassName="relative z-10 shrink-0 px-4 py-1.5 es-rule-b"
                />
              )}
              <PageToolbarProvider value={toolbar.slot}>
                <PageTabsTrailingProvider value={tabsTrailing.slot}>
                  <SandboxSwitcherTarget.Provider value={switcherTarget}>
                    <NavigationOpener.Provider value={opener}>{children}</NavigationOpener.Provider>
                  </SandboxSwitcherTarget.Provider>
                </PageTabsTrailingProvider>
              </PageToolbarProvider>
            </PanelFrame.Provider>
          </div>
        </div>
      </div>

      <AskPalette
        open={askOpen}
        onOpenChange={setAskOpen}
        products={nav.products}
        settings={nav.settings}
      />
    </div>
  )
  return hosting ? <HostingScope>{shell}</HostingScope> : shell
}
