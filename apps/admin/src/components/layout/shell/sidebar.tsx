/**
 * The admin sidebar: Assistant, Your stack, Products, then Settings. Every row is one
 * line; the detail opens in a panel beside it on hover or focus, and the open
 * product's pages are the tabs at the top of the frame. Collapsed, the same
 * items become a 56px rail with the same panels. On a phone it is a drawer,
 * where a tap opens the detail in place.
 */
import { useRef, useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import {
  Activity, ArrowLeft, Bell, BookOpen, Bot, Box, Braces, Bug, ChevronDown, ChevronRight, CircleDashed, Clock, Gauge,
  KeyRound, Lock, Plug, Plus, Search, Send, Sparkles, TriangleAlert, Workflow, type LucideIcon,
} from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { cn } from '@/lib/utils'
import { replayMask } from '@/lib/replay-privacy'
import { ChatSessionsList } from '../sidebar/chat-sessions-list'
import {
  HoverPanel,
  PanelActions,
  PanelFacts,
  PanelHeader,
  PanelText,
} from './hover-panel'
import { pageIsOn, type Product } from './products'
import {
  useAssistantItems,
  useStack,
  type AssistantAction,
  type AssistantItem,
  type StackItem,
  type Tone,
} from './signals'
import { useActiveTabVisible } from './use-active-tab-visible'
import { HostingPicker } from './hosting-picker'
import { useHostingInfo } from './hosting-scope'
import { hostingGroups } from './hosting-navigation'
import type { ConsoleNav } from './use-console-nav'

/* ── Pieces ─────────────────────────────────────────────────────────────── */

export const ROW =
  'group flex h-8 w-full min-w-0 items-center gap-2.5 rounded-md px-2 text-left text-sm outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] max-md:h-10 max-md:text-base'
export const ROW_IDLE =
  'text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50 active:bg-[var(--es-press)]'
export const ROW_ON = 'bg-[var(--es-press)] font-medium text-brand-main-50 shadow-[var(--es-selected-shadow)]'
export const LABEL =
  'flex h-[26px] items-center gap-2 px-2 pt-1.5 text-xs text-brand-main-400'
export const RAIL_BTN =
  'relative grid size-9 shrink-0 place-items-center rounded-md text-brand-main-400 outline-none transition-colors duration-150 hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'

export function Chip({ children }: { children: ReactNode }) {
  return (
    <span className="shrink-0 rounded-sm bg-[var(--es-press)] px-1.5 text-xs leading-5 font-medium text-brand-main-400">
      {children}
    </span>
  )
}

export function Label({
  children,
  trailing,
}: {
  children: ReactNode
  trailing?: ReactNode
}) {
  return (
    <div className={LABEL}>
      <span className="min-w-0 flex-1 truncate">{children}</span>
      {trailing}
    </div>
  )
}

/** A row that goes somewhere: a router link, an outside link, or a button. */
export function RowLink({
  to,
  search,
  href,
  onSelect,
  expanded,
  on,
  className,
  children,
  onNavigate,
}: {
  to?: string
  search?: Record<string, unknown>
  href?: string
  onSelect?: () => void
  expanded?: boolean
  on?: boolean
  className?: string
  children: ReactNode
  onNavigate?: () => void
}) {
  const cls = cn(ROW, on ? ROW_ON : ROW_IDLE, className)
  if (to) {
    return (
      <Link
        to={to as never}
        search={search as never}
        aria-current={on ? 'page' : undefined}
        className={cls}
        onClick={onNavigate}
      >
        {children}
      </Link>
    )
  }
  if (href) {
    return (
      <a
        href={href}
        target="_blank"
        rel="noreferrer"
        className={cls}
        onClick={onNavigate}
      >
        {children}
      </a>
    )
  }
  return (
    <button type="button" aria-expanded={expanded} className={cls} onClick={onSelect}>
      {children}
    </button>
  )
}

/* ── Assistant ──────────────────────────────────────────────────────────── */

const TONE_CLASS: Record<Tone, string> = {
  bad: 'es-tone-bad',
  warn: 'es-tone-warn',
  info: 'es-tone-info',
}

// Keep navigation usable before any external provider artwork loads.
const SIGNAL_ICONS: Record<string, LucideIcon> = {
  'lucide:bot': Bot, 'lucide:box': Box, 'lucide:bug': Bug, 'lucide:clock': Clock,
  'lucide:gauge': Gauge, 'lucide:key-round': KeyRound, 'lucide:lock': Lock,
  'lucide:plug': Plug, 'lucide:send': Send, 'lucide:sparkles': Sparkles,
  'lucide:triangle-alert': TriangleAlert, 'solar:bell-linear': Bell,
}

function SignalIcon({ icon, className }: { icon: string; className: string }) {
  const Icon = SIGNAL_ICONS[icon] ?? CircleDashed
  return <Icon aria-hidden className={className} />
}

function ToneTile({
  tone,
  icon,
  size = 'sm',
}: {
  tone: Tone
  icon: string
  size?: 'sm' | 'md'
}) {
  return (
    <span
      aria-hidden
      className={cn(
        TONE_CLASS[tone],
        'grid shrink-0 place-items-center rounded bg-(--tone-soft) text-(--tone)',
        // A small tile takes a 16px icon's footprint in a row, so it centres
        // on the same column as the other icons and its label lines up.
        size === 'sm' ? '-mx-0.5 size-5' : 'size-6',
      )}
    >
      <SignalIcon
        icon={icon}
        className={size === 'sm' ? 'size-3' : 'size-3.5'}
      />
    </span>
  )
}

function Dot({ state }: { state: 'ok' | 'off' | 'bad' | 'warn' }) {
  return (
    <span
      aria-hidden
      className={cn(
        'size-[7px] shrink-0 rounded-full',
        state === 'ok' && 'bg-[var(--es-ok)]',
        state === 'bad' && 'bg-[var(--es-bad)]',
        state === 'warn' && 'bg-[var(--es-warn)]',
        state === 'off' &&
          'shadow-[inset_0_0_0_1.5px_var(--color-brand-main-400)]',
      )}
    />
  )
}

/**
 * A row's trailing dot, in a 20px slot: the size of a group label's trailing
 * control (Your stack's +), so the dots centre under it.
 */
function RowDot({ state }: { state: 'ok' | 'off' | 'bad' | 'warn' }) {
  return (
    <span className="grid w-5 shrink-0 place-items-center">
      <Dot state={state} />
    </span>
  )
}

function ActionButton({
  action,
  variant,
}: {
  action: AssistantAction
  variant: 'default' | 'outline'
}) {
  if ('to' in action) {
    return (
      <Button asChild size="xs" variant={variant} className="px-2.5">
        <Link to={action.to as never} search={action.search as never}>
          {action.label}
        </Link>
      </Button>
    )
  }
  if ('href' in action) {
    return (
      <Button asChild size="xs" variant={variant} className="px-2.5">
        <a href={action.href} target="_blank" rel="noreferrer">
          {action.label}
        </a>
      </Button>
    )
  }
  return (
    <Button
      size="xs"
      variant={variant}
      className="px-2.5"
      onClick={action.onSelect}
    >
      {action.label}
    </Button>
  )
}

/** Where a row goes when clicked: the item's main action. */
function actionTarget(action?: AssistantAction): {
  to?: string
  search?: Record<string, unknown>
  href?: string
  onSelect?: () => void
} {
  if (!action) return {}
  if ('to' in action) return { to: action.to, search: action.search }
  if ('href' in action) return { href: action.href }
  return { onSelect: action.onSelect }
}

function AssistantPanel({ item }: { item: AssistantItem }) {
  return (
    <>
      <PanelHeader
        lead={<ToneTile tone={item.tone} icon={item.icon} size="md" />}
        title={item.title}
      />
      <PanelText>{item.text}</PanelText>
      {item.facts && <PanelFacts facts={item.facts} />}
      {(item.primary || item.secondary || item.dismiss) && (
        <PanelActions>
          {item.primary && (
            <ActionButton action={item.primary} variant="default" />
          )}
          {item.secondary && (
            <ActionButton action={item.secondary} variant="outline" />
          )}
          {item.dismiss && (
            <button
              type="button"
              onClick={item.dismiss}
              className="ml-auto rounded px-1.5 py-1 text-xs text-brand-main-400 outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
            >
              Dismiss
            </button>
          )}
        </PanelActions>
      )}
    </>
  )
}

/**
 * One assistant row. With a pointer, clicking runs the main action and the
 * detail is in the hover panel; on a phone, a tap opens the detail in place.
 */
function AssistantRow({
  item,
  touch,
  onNavigate,
}: {
  item: AssistantItem
  touch: boolean
  onNavigate?: () => void
}) {
  const [open, setOpen] = useState(false)
  const body = (
    <>
      <ToneTile tone={item.tone} icon={item.icon} />
      <span className="min-w-0 flex-1 truncate">{item.title}</span>
      {item.critical && <RowDot state={item.tone === 'bad' ? 'bad' : 'warn'} />}
      {touch && (
        <ChevronDown aria-hidden
          className={cn(
            'size-4 shrink-0 text-brand-main-400 transition-transform',
            open && 'rotate-180',
          )}
        />
      )}
    </>
  )
  if (!touch) {
    return (
      <HoverPanel panel={<AssistantPanel item={item} />}>
        <RowLink {...actionTarget(item.primary)} onNavigate={onNavigate}>
          {body}
        </RowLink>
      </HoverPanel>
    )
  }
  return (
    <div>
      <RowLink onSelect={() => setOpen((o) => !o)}>{body}</RowLink>
      {open && (
        <div
          className="mx-2 mb-2 mt-1 rounded-lg bg-[var(--es-raised-bg)] p-3 shadow-[var(--es-shadow-raised)]"
          onClick={(e) =>
            (e.target as HTMLElement).closest('a') && onNavigate?.()
          }
        >
          <AssistantPanel item={item} />
        </div>
      )}
    </div>
  )
}

function AssistantSection({
  touch,
  onNavigate,
}: {
  touch: boolean
  onNavigate?: () => void
}) {
  const { shown, total } = useAssistantItems()
  if (shown.length === 0) return null
  // Items can carry customer content (an issue title, a model name).
  return (
    <section aria-label="Assistant" {...replayMask}>
      <Label
        trailing={
          total > shown.length ? (
            <span className="tabular-nums text-brand-main-500">{total}</span>
          ) : undefined
        }
      >
        Assistant
      </Label>
      <div className="flex flex-col gap-px">
        {shown.map((item) => (
          <AssistantRow
            key={item.id}
            item={item}
            touch={touch}
            onNavigate={onNavigate}
          />
        ))}
      </div>
    </section>
  )
}

/* ── Your stack ─────────────────────────────────────────────────────────── */

const AGENT_ICON = 'lucide:bot'
const PROVIDER_ICON = 'lucide:plug'

function stackHome(item: StackItem) {
  return item.kind === 'agent'
    ? `/deployments/agents/${item.id}/chat`
    : '/vault/llm-providers'
}

function stackDot(item: StackItem): 'ok' | 'off' {
  if (item.kind === 'agent') return item.enabled && item.deployed ? 'ok' : 'off'
  return item.active ? 'ok' : 'off'
}

function StackPanel({ item }: { item: StackItem }) {
  if (item.kind === 'agent') {
    const state = !item.enabled
      ? 'Disabled'
      : item.deployed
        ? 'Deployed'
        : 'Not deployed'
    const base = `/deployments/agents/${item.id}`
    return (
      <>
        <PanelHeader
          lead={
            <SignalIcon
              icon={AGENT_ICON}
              className="size-4 text-brand-main-400"
            />
          }
          title={item.name}
          chip={
            <span className="flex items-center gap-1.5">
              <Dot state={stackDot(item)} />
              <Chip>{state}</Chip>
            </span>
          }
        />
        {item.description && <PanelText>{item.description}</PanelText>}
        {item.model && <PanelFacts facts={[['Model', item.model]]} />}
        <PanelActions>
          <Button asChild size="xs" className="px-2.5">
            <Link to={`${base}/chat` as never}>Chat</Link>
          </Button>
          <Button asChild size="xs" variant="outline" className="px-2.5">
            <Link to={`${base}/overview` as never}>Overview</Link>
          </Button>
          <Button asChild size="xs" variant="outline" className="px-2.5">
            <Link to={`${base}/automations` as never}>Automations</Link>
          </Button>
        </PanelActions>
      </>
    )
  }
  return (
    <>
      <PanelHeader
        lead={
          <SignalIcon
            icon={PROVIDER_ICON}
            className="size-4 text-brand-main-400"
          />
        }
        title={item.name}
        chip={
          <span className="flex items-center gap-1.5">
            <Dot state={stackDot(item)} />
            <Chip>{item.active ? 'Active' : 'Inactive'}</Chip>
          </span>
        }
      />
      <PanelFacts
        facts={[['Models on', `${item.models} of ${item.available}`]]}
      />
      <PanelActions>
        <Button asChild size="xs" variant="outline" className="px-2.5">
          <Link to="/vault/llm-providers">Providers</Link>
        </Button>
      </PanelActions>
    </>
  )
}

function StackSection({
  nav,
  touch,
  onNavigate,
}: {
  nav: ConsoleNav
  touch: boolean
  onNavigate?: () => void
}) {
  const { items, moreAgents, setup, setupProgress } = useStack()
  if (items.length === 0 && setup.length === 0) return null
  // Agent and provider names are customer content.
  return (
    <section aria-label="Your stack" {...replayMask}>
      <Label
        trailing={
          setupProgress ? (
            <span className="tabular-nums text-brand-main-500">
              {setupProgress}
            </span>
          ) : (
            <Link
              to="/deployments/agents"
              search={{ tab: 'agents', createTab: 'basics' } as never}
              className="-my-1 grid size-5 place-items-center rounded text-brand-main-400 hover:bg-[var(--es-hover)] hover:text-brand-main-50"
              onClick={onNavigate}
            >
              <span className="sr-only">Create an agent</span>
              <Plus aria-hidden className="size-3.5" />
            </Link>
          )
        }
      >
        Your stack
      </Label>
      <div className="flex flex-col gap-px">
        {items.map((item) => {
          const on = item.kind === 'agent' && nav.agentId === item.id
          const row = (
            <RowLink to={stackHome(item)} on={on} onNavigate={onNavigate}>
              <SignalIcon
                icon={item.kind === 'agent' ? AGENT_ICON : PROVIDER_ICON}
                className={cn(
                  'size-4 shrink-0',
                  on ? 'text-brand-main-50' : 'text-brand-main-400',
                )}
              />
              <span className="min-w-0 flex-1 truncate">{item.name}</span>
              <RowDot state={stackDot(item)} />
            </RowLink>
          )
          const key = `${item.kind}:${item.id}`
          return touch ? (
            <div key={key}>{row}</div>
          ) : (
            <HoverPanel key={key} panel={<StackPanel item={item} />}>
              {row}
            </HoverPanel>
          )
        })}
        {moreAgents > 0 && (
          <RowLink
            to="/deployments/agents"
            onNavigate={onNavigate}
            className="text-brand-main-400"
          >
            <span className="size-4 shrink-0" />
            <span className="min-w-0 flex-1 truncate">
              {moreAgents === 1 ? '1 more agent' : `${moreAgents} more agents`}
            </span>
          </RowLink>
        )}
        {setup.map((step) => (
          <RowLink
            key={step.id}
            to={step.href}
            onNavigate={onNavigate}
            className="text-brand-main-400 shadow-[inset_0_0_0_1px_var(--es-edge)] hover:shadow-none"
          >
            <SignalIcon
              icon={step.icon || 'lucide:circle-dashed'}
              className="size-4 shrink-0 text-brand-main-400"
            />
            <span className="min-w-0 flex-1 truncate">{step.label}</span>
          </RowLink>
        ))}
      </div>
    </section>
  )
}

/* ── Products ───────────────────────────────────────────────────────────── */

function ProductPanel({
  product,
  pathname,
}: {
  product: Product
  pathname: string
}) {
  return (
    <div className="-m-1">
      <div className="px-2 pb-1 pt-0.5 font-head text-base font-semibold text-brand-main-50">
        {product.label}
      </div>
      <div className="flex flex-col gap-px">
        {product.pages.map((page) => {
          const on = pageIsOn(page, pathname)
          return (
            <RowLink key={page.href} to={page.externalHref ? undefined : page.href} href={page.externalHref} on={on}>
              <Iconify.Icon
                icon={page.icon}
                className={cn(
                  'size-4 shrink-0',
                  on ? 'text-brand-main-50' : 'text-brand-main-400',
                )}
              />
              <span className="min-w-0 flex-1 truncate">{page.label}</span>
              {page.badge && <Chip>{page.badge}</Chip>}
            </RowLink>
          )
        })}
      </div>
    </div>
  )
}

function ProductRow({
  product,
  nav,
  dim = false,
  touch,
  onNavigate,
}: {
  product: Product
  nav: ConsoleNav
  /** Another row (the open agent in Your stack) holds the selection. */
  dim?: boolean
  touch: boolean
  onNavigate?: () => void
}) {
  const on = nav.current?.id === product.id && !dim
  const [open, setOpen] = useState(on)
  const icon = (
    <product.Icon
      aria-hidden
      className={cn(
        'size-4 shrink-0',
        on ? 'text-brand-main-50' : 'text-brand-main-400',
      )}
    />
  )
  if (touch && product.pages.length > 1) {
    return (
      <div>
        <RowLink on={on} expanded={open} onSelect={() => setOpen((o) => !o)}>
          {icon}
          <span className="min-w-0 flex-1 truncate">{product.label}</span>
          <ChevronDown aria-hidden
            className={cn(
              'size-4 shrink-0 text-brand-main-400 transition-transform',
              open && 'rotate-180',
            )}
          />
        </RowLink>
        {open && (
          <div className="flex flex-col gap-px pl-8">
            {product.pages.map((page) => (
              <RowLink
                key={page.href}
                to={page.externalHref ? undefined : page.href}
                href={page.externalHref}
                on={pageIsOn(page, nav.pathname)}
                onNavigate={onNavigate}
              >
                <span className="min-w-0 flex-1 truncate">{page.label}</span>
                {page.badge && <Chip>{page.badge}</Chip>}
              </RowLink>
            ))}
          </div>
        )}
      </div>
    )
  }
  const row = (
    <RowLink to={product.pages[0].href} on={on} onNavigate={onNavigate}>
      {icon}
      <span className="min-w-0 flex-1 truncate">{product.label}</span>
    </RowLink>
  )
  if (touch || product.pages.length < 2) return row
  return (
    <HoverPanel
      panel={<ProductPanel product={product} pathname={nav.pathname} />}
    >
      {row}
    </HoverPanel>
  )
}

/* ── Expanded sidebar ───────────────────────────────────────────────────── */

/** One box for asking the assistant and jumping to a page (⌘K). */
function AskBox({ onAsk }: { onAsk: () => void }) {
  return (
    <button
      type="button"
      onClick={onAsk}
      aria-keyshortcuts="Meta+K"
      className="es-control mb-1.5 flex h-8 w-full shrink-0 items-center gap-2.5 rounded-md px-2 text-sm text-brand-main-400 outline-none transition-colors hover:text-brand-main-200 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] max-md:h-10 max-md:text-base"
    >
      <Sparkles aria-hidden
        className="size-4 shrink-0 text-brand-main-300"
      />
      <span className="min-w-0 flex-1 truncate text-left">Ask or go to…</span>
      <kbd className="hidden font-mono text-[11px] text-brand-main-400 md:inline">
        ⌘K
      </kbd>
    </button>
  )
}

export function ExpandedSidebar({
  nav,
  onAsk,
  touch = false,
  onNavigate,
}: {
  nav: ConsoleNav
  onAsk: () => void
  touch?: boolean
  onNavigate?: () => void
}) {
  const hosting = nav.current?.id === 'hosting'
  const info = useHostingInfo()
  const hostingNav = useRef<HTMLElement>(null)
  useActiveTabVisible(hostingNav, nav.pathname)
  return (
    <nav ref={hosting ? hostingNav : undefined}
      aria-label="Main"
      className={cn('flex h-full min-h-0 w-[var(--es-sidebar-drag-w,var(--es-sidebar-w,15rem))] flex-col px-2.5 pb-2.5 pt-0.5 max-md:w-full',
        hosting && 'hosting-navigation scrollbar-hide')}
    >
      {hosting && info?.projects ? <ProjectsSidebar nav={nav} projects={info.projects} /> : hosting ? (
        <>
          <Link to={info?.project ? '/hosting' : '/'} activeOptions={{ exact: true }}
            onClick={onNavigate} className="hosting-row hosting-back">
            <ArrowLeft aria-hidden size={15} />{info?.project ? 'All projects' : 'All products'}
          </Link>
          <HostingFinder onAsk={onAsk} />
        </>
      ) : <AskBox onAsk={onAsk} />}
      {hosting && info?.projects ? null : hosting
        ? <HostingLinks nav={nav} onNavigate={onNavigate} />
        : <MainLinks nav={nav} touch={touch} onNavigate={onNavigate} />}
    </nav>
  )
}

const hostingIcons: Partial<Record<Product['id'], LucideIcon>> = {
  observability: Activity, gateway: Workflow, agents: Sparkles, functions: Braces, memory: BookOpen,
}

function ProjectsSidebar({ projects, nav }: {
  projects: Array<{ id: string; name: string; slug: string; mark: ReactNode }>
  nav: ConsoleNav
}) {
  return (
    <>
      {!!projects.length && <span className="hosting-group-name">Projects</span>}
      {projects.map((project) => (
        <Link key={project.id} to="/hosting/$project/production" params={{ project: project.slug }}
          className="hosting-row" {...replayMask}>
          <span className="-mx-0.5 grid size-5 shrink-0 place-items-center">{project.mark}</span>
          <span className="truncate">{project.name}</span>
        </Link>
      ))}
      <span className="hosting-group-name">Products</span>
      {nav.products.map(({ id, label, pages, Icon: Default }) => {
        const Icon = hostingIcons[id] ?? Default
        const page = pages.find((item) => !item.badge)
        return id !== 'sandboxes' && page && (
          <Link key={id} to={page.href as never} className="hosting-row" aria-current={id === 'hosting' ? 'page' : undefined}
            data-tab-on={id === 'hosting' ? '' : undefined}>
            <Icon size={16} aria-hidden />{label}
          </Link>
        )
      })}
    </>
  )
}

function MainLinks({ nav, touch, onNavigate }: {
  nav: ConsoleNav
  touch: boolean
  onNavigate?: () => void
}) {
  // An agent in Your stack carries the selection itself, like an instance
  // in cloud; the Agents product only lights up when the agent isn't listed.
  const { items } = useStack()
  const agentListed =
    !!nav.agentId &&
    items.some((i) => i.kind === 'agent' && i.id === nav.agentId)
  return (
    <>
      <div className="-mx-2.5 flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto px-2.5 pb-4 scrollbar-hide [mask-image:linear-gradient(to_bottom,black_calc(100%-1.5rem),transparent)]">
        <AssistantSection touch={touch} onNavigate={onNavigate} />
        {nav.inChat ? (
          <section aria-label="Chats" {...replayMask}>
            <ChatSessionsList />
          </section>
        ) : (
          <StackSection nav={nav} touch={touch} onNavigate={onNavigate} />
        )}
        <section aria-label="Products">
          <Label>Products</Label>
          <div className="flex flex-col gap-px">
            {nav.products.map((p) => (
              <ProductRow
                key={p.id}
                product={p}
                nav={nav}
                dim={agentListed && p.id === 'agents'}
                touch={touch}
                onNavigate={onNavigate}
              />
            ))}
          </div>
        </section>
      </div>
      <ProductRow
        product={nav.settings}
        nav={nav}
        touch={touch}
        onNavigate={onNavigate}
      />
    </>
  )
}

function HostingFinder({ onAsk }: { onAsk: () => void }) {
  const info = useHostingInfo()
  return (
    <button type="button" className="hosting-find" onClick={info?.start ?? onAsk} aria-keyshortcuts="/ Meta+K Control+K">
      <Search size={15} aria-hidden />
      <span className="min-w-0 flex-1 truncate" {...replayMask}>Find in {info?.name || 'Hosting'}</span>
      <kbd aria-hidden>/</kbd>
    </button>
  )
}

function HostingLinks({ nav, rail = false, onNavigate }: {
  nav: ConsoleNav
  rail?: boolean
  onNavigate?: () => void
}) {
  const info = useHostingInfo()
  const groups = hostingGroups([...nav.products, nav.settings], info)
  const [closed, setClosed] = useState<Record<string, boolean>>({})
  return (
    <div className={rail ? 'min-h-0 flex-1 overflow-y-auto px-1 scrollbar-hide' : 'hosting-groups'}>
      {groups.map(({ name, links }) => (
        <div key={name} className={rail ? 'flex flex-col gap-px' : 'hosting-group'}>
          {name && (rail
            ? <hr className="my-1 w-6 self-center border-[var(--es-edge)]" />
            : <button type="button" className="hosting-group-name" aria-expanded={!closed[name]}
                onClick={() => setClosed({ ...closed, [name]: !closed[name] })}>
                {name}{closed[name] && <ChevronRight size={13} aria-hidden />}
              </button>)}
          {links.map(({ Icon, label, href, search, picker, count, disabled, instance, action }) => {
            const section = info?.active ?? 'overview'
            const on = section === 'overview' ? href === '/hosting' : picker === section || (section === 'stores' && !!search)
            const content = (
              <>
                <Icon aria-hidden size={16} />
                <span className={rail ? 'sr-only' : 'min-w-0 flex-1 truncate'}>{label}</span>
                {!rail && !!count && <span className="hosting-count">{count}</span>}
                {disabled && <span className={rail ? 'sr-only' : 'text-xs'}>{disabled}</span>}
                {instance && <span className="sr-only"> (instance)</span>}
              </>
            )
            const className = rail ? cn(RAIL_BTN, on && ROW_ON) : 'hosting-row'
            if (disabled || action) return (
              <button key={label} type="button" disabled={!!disabled} className={className} onClick={action}>
                {content}
              </button>
            )
            if (instance) return (
              <Link key={label} to={href as never} className={className} onClick={onNavigate}
                title={label + ' for this instance'}>{content}</Link>
            )
            if (picker && info?.[picker]) return (
              <HostingPicker key={label} picker={picker} choices={info[picker]} className={className} active={on}>
                {content}
              </HostingPicker>
            )
            if (href === '/hosting') return (
              <Link key={label} {...(info?.project
                ? { to: '/hosting/$project/production' as const, params: { project: info.project.slug } }
                : { to: '/hosting' as const })} activeOptions={{ exact: true }} aria-current={on ? 'page' : undefined}
                data-tab-on={on ? '' : undefined} className={className} onClick={onNavigate}>
                {content}
              </Link>
            )
            if (rail) return (
              <HoverPanel key={label} panel={label} sideOffset={8}>
                <Link to={href as never} search={search as never} aria-current={on ? 'page' : undefined} className={className}>
                  {content}
                </Link>
              </HoverPanel>
            )
            return (
              <RowLink key={label} to={href} search={search} on={on} onNavigate={onNavigate} className={className}>
                {content}
              </RowLink>
            )
          })}
        </div>
      ))}
    </div>
  )
}

/* ── Rail ───────────────────────────────────────────────────────────────── */

function initials(name: string) {
  const parts = name
    .replace(/[-_.]+/g, ' ')
    .trim()
    .split(/\s+/)
  return (
    (
      (parts[0]?.[0] ?? '') + (parts[1]?.[0] ?? parts[0]?.[1] ?? '')
    ).toUpperCase() || '?'
  )
}

/** Your agents on the rail, as initials; a green mark when deployed. */
function RailStack({ nav }: { nav: ConsoleNav }) {
  const { items } = useStack()
  const agents = items.filter((i) => i.kind === 'agent')
  if (agents.length === 0) return null
  return (
    <>
      {agents.map((item) => {
        const on = nav.agentId === item.id
        return (
          <HoverPanel
            key={item.id}
            panel={<StackPanel item={item} />}
            sideOffset={8}
          >
            <Link
              to={stackHome(item) as never}
              aria-current={on ? 'page' : undefined}
              className={cn(
                RAIL_BTN,
                on && ROW_ON,
              )}
              {...replayMask}
            >
              <span className="sr-only">{item.name}</span>
              <span
                aria-hidden
                className="es-control relative grid size-7 place-items-center rounded-md text-xs font-semibold text-brand-main-200"
              >
                {initials(item.name)}
                {stackDot(item) === 'ok' && (
                  <span className="absolute -right-0.5 -top-0.5 size-2 rounded-full bg-[var(--es-ok)] shadow-[0_0_0_2px_var(--color-brand-main-950)] light:shadow-[0_0_0_2px_var(--color-brand-main-900)]" />
                )}
              </span>
            </Link>
          </HoverPanel>
        )
      })}
      <hr className="my-1 w-6 border-0 border-t border-[var(--es-edge)]" />
    </>
  )
}

/** The assistant on the rail: a bell with a count, its items in the panel. */
function RailAssistant() {
  const { shown } = useAssistantItems()
  if (shown.length === 0) return null
  const urgent = shown.some((i) => i.critical || i.tone === 'bad')
  return (
    <HoverPanel
      sideOffset={8}
      panel={
        <div className="-m-1" {...replayMask}>
          <div className="px-2 pb-1 pt-0.5 font-head text-base font-semibold text-brand-main-50">
            Assistant
          </div>
          <div className="flex flex-col gap-px">
            {shown.map((item) => (
              <RowLink key={item.id} {...actionTarget(item.primary)}>
                <ToneTile tone={item.tone} icon={item.icon} />
                <span className="min-w-0 flex-1 truncate">{item.title}</span>
              </RowLink>
            ))}
          </div>
        </div>
      }
    >
      <button type="button" className={RAIL_BTN}>
        <span className="sr-only">Assistant</span>
        <Bell aria-hidden className="size-4.5" />
        <span
          aria-hidden
          className={cn(
            'absolute right-0.5 top-0.5 grid h-4 min-w-4 place-items-center rounded-full px-1 text-xs leading-none font-semibold',
            urgent
              ? 'bg-[var(--es-bad)] text-brand-main-950'
              : 'bg-brand-main-50 text-brand-main-950',
          )}
        >
          {shown.length}
        </span>
      </button>
    </HoverPanel>
  )
}

function RailProduct({
  product,
  nav,
  dim = false,
}: {
  product: Product
  nav: ConsoleNav
  dim?: boolean
}) {
  const on = nav.current?.id === product.id && !dim
  const panel =
    product.pages.length > 1 ? (
      <ProductPanel product={product} pathname={nav.pathname} />
    ) : (
      <span className="font-head text-base font-semibold text-brand-main-50">
        {product.label}
      </span>
    )
  return (
    <HoverPanel panel={panel} sideOffset={8}>
      <Link
        to={product.pages[0].href as never}
        aria-current={on ? 'page' : undefined}
        className={cn(
          RAIL_BTN,
          on && ROW_ON,
        )}
      >
        <span className="sr-only">{product.label}</span>
        <product.Icon aria-hidden className="size-4.5" />
      </Link>
    </HoverPanel>
  )
}

export function RailSidebar({
  nav,
  onAsk,
}: {
  nav: ConsoleNav
  onAsk: () => void
}) {
  const hosting = nav.current?.id === 'hosting'
  const info = useHostingInfo()
  return (
    <nav
      aria-label="Main"
      className="flex h-full min-h-0 w-[var(--es-sidebar-drag-w,3.5rem)] flex-col items-center gap-1 pb-2.5 pt-0.5"
    >
      {hosting && (
        <HoverPanel panel={info?.project ? 'All projects' : 'All products'} sideOffset={8}>
          <Link to={info?.project ? '/hosting' : '/'} className={RAIL_BTN}>
            <span className="sr-only">{info?.project ? 'All projects' : 'All products'}</span>
            <ArrowLeft aria-hidden className="size-4.5" />
          </Link>
        </HoverPanel>
      )}
      <HoverPanel
        panel={
          <span className="font-head text-base font-semibold text-brand-main-50">
            Ask or go to{' '}
            <kbd className="font-mono text-xs text-brand-main-400">⌘K</kbd>
          </span>
        }
        sideOffset={8}
      >
        <button
          type="button"
          onClick={info?.start ?? onAsk}
          aria-keyshortcuts="Meta+K"
          className={cn(RAIL_BTN, 'es-control')}
        >
          <span className="sr-only">{hosting ? 'Find in Hosting' : 'Ask or go to'}</span>
          {hosting ? <Search aria-hidden size={16} /> : <Sparkles aria-hidden className="size-4.5" />}
        </button>
      </HoverPanel>
      {hosting && !info?.projects ? <HostingLinks nav={nav} rail /> : <MainRailLinks nav={nav} />}
    </nav>
  )
}

function MainRailLinks({ nav }: { nav: ConsoleNav }) {
  const { items } = useStack()
  const agentListed =
    !!nav.agentId &&
    items.some((i) => i.kind === 'agent' && i.id === nav.agentId)
  return (
    <>
      <RailAssistant />
      <hr className="my-1 w-6 border-0 border-t border-[var(--es-edge)]" />
      <div className="flex min-h-0 flex-1 flex-col items-center gap-1 overflow-y-auto scrollbar-hide">
        <RailStack nav={nav} />
        {nav.products.map((p) => (
          <RailProduct
            key={p.id}
            product={p}
            nav={nav}
            dim={agentListed && p.id === 'agents'}
          />
        ))}
      </div>
      <RailProduct product={nav.settings} nav={nav} />
    </>
  )
}
