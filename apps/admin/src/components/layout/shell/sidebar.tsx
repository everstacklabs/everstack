/**
 * The admin sidebar: Products, Pinned and Recent, Your stack, then the
 * Assistant and Settings. Products never move: nothing above them or inside
 * them changes height as data arrives. Every row is one
 * line; the detail opens in a panel beside it on hover or focus, and the open
 * product's pages are the tabs at the top of the frame. Collapsed, the same
 * items become a 56px rail with the same panels. On a phone it is a drawer,
 * where a tap opens the detail in place.
 */
import { Fragment, useContext, useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
import {
  ArrowLeft, Bell, Bot, Box, Bug, ChevronDown, ChevronRight, CircleDashed, Clock, Gauge,
  KeyRound, Lock, Plug, Plus, Search, Send, Sparkles, TriangleAlert, type LucideIcon,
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
import { NavigationAction } from './bar-menu'
import { HostingPicker } from './hosting-picker'
import { useHostingInfo } from './hosting-scope'
import { hostingGroups } from './hosting-navigation'
import type { ConsoleNav } from './use-console-nav'
import { useDeploymentsNavCounts } from '@/components/deployments-live/use-deployments'
import { usePlaces, type ShownPlace } from '@/components/deployments-live/places'
import { PlaceMark } from '@/components/deployments-live/place-mark'
import { useDeploymentsNav } from '@/lib/hosting-redesign'
import { deploymentsPageCount, NavCount } from './deployments-counts'

/* ── Pieces ─────────────────────────────────────────────────────────────── */

export const ROW =
  'group flex h-[30px] w-full min-w-0 items-center gap-2.5 rounded-md px-2 text-left text-sm outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] max-md:h-10 max-md:text-base'
export const ROW_IDLE =
  'text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50 active:bg-[var(--es-press)]'
export const ROW_ON = 'bg-[var(--es-press)] font-medium text-brand-main-50 shadow-[var(--es-selected-shadow)]'
export const LABEL =
  'flex h-6 items-center gap-2 px-2 pt-1 text-xs text-brand-main-400'
export const RAIL_BTN =
  'relative grid size-9 shrink-0 place-items-center rounded-md text-brand-main-400 outline-none transition-colors duration-150 hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'

function rowClass(on?: boolean, disabled = false) {
  return cn(ROW, disabled ? 'cursor-default text-brand-main-400' : on ? ROW_ON : ROW_IDLE)
}

function RowIcon({ Icon, on }: { Icon: LucideIcon; on?: boolean }) {
  return <Icon aria-hidden className={cn('size-4 shrink-0', on ? 'text-brand-main-50' : 'text-brand-main-400')} />
}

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
  const cls = cn(rowClass(on), className)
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

/* ── Pinned and Recent ──────────────────────────────────────────────────── */

const PLACE_ROW = 'h-7 gap-[9px] text-[13px] max-md:h-10 max-md:text-base'

function PlaceRow({ place, onNavigate }: { place: ShownPlace; onNavigate?: () => void }) {
  return (
    <RowLink to={place.to} onNavigate={onNavigate} className={PLACE_ROW}>
      <PlaceMark mark={place.mark} project={place.kind === 'project'} />
      <span className="min-w-0 flex-1 truncate">
        {place.name}
        {place.suffix && <span className="font-normal text-brand-main-400"> {place.suffix}</span>}
      </span>
      {place.tone && (
        <>
          <RowDot state={place.tone} />
          <span className="sr-only">{place.tone === 'bad' ? ', needs you' : ', changed'}</span>
        </>
      )}
    </RowLink>
  )
}

const PLACE_EMPTY = 'mx-2 mt-0.5 text-xs text-brand-main-450'

/* Loading rows keep a loaded row's anatomy and height, tone on tone. */
const HOLD_WIDTHS = ['w-[58%]', 'w-[44%]', 'w-[66%]', 'w-[50%]']

function HoldRow({ i, className }: { i: number; className?: string }) {
  return (
    <div aria-hidden className={cn(ROW, 'pointer-events-none', className)}>
      <span className="size-4 shrink-0 rounded-[5px] bg-[var(--es-skel)]" />
      <span className={cn('h-2.5 rounded-sm bg-[var(--es-skel)]', HOLD_WIDTHS[i % HOLD_WIDTHS.length])} />
    </div>
  )
}

/** A list's rows while it loads, as many as it drew last time. */
function PlaceHold({ rows, empty }: { rows: number; empty: string }) {
  if (!rows) return <p aria-hidden className={cn(PLACE_EMPTY, 'invisible')}>{empty}</p>
  return (
    <div className="flex flex-col">
      {Array.from({ length: rows }, (_, i) => <HoldRow key={i} i={i} className={PLACE_ROW} />)}
    </div>
  )
}

/**
 * Pinned and Recent, under Products (plan 9.1). They read this browser's
 * storage, so they draw with the first paint and never push Products.
 */
function PlacesSection({ onNavigate, steady }: { onNavigate?: () => void; steady?: boolean }) {
  // The remembered nav draws them as early as the products it sits under.
  return useDeploymentsNav() || steady ? <Places onNavigate={onNavigate} /> : null
}

const PINS_EMPTY = 'Star a project to keep it here'
const RECENTS_EMPTY = 'Nothing opened yet'

function Places({ onNavigate }: { onNavigate?: () => void }) {
  const { ready, hold, pins, recents } = usePlaces()
  if (!ready) return null
  // Names are customer content.
  return (
    <>
      <section aria-label="Pinned" aria-busy={hold ? true : undefined} className="mt-1.5" {...replayMask}>
        <Label>Pinned</Label>
        {hold ? <PlaceHold rows={hold.pins} empty={PINS_EMPTY} /> : pins.length ? (
          <div className="flex flex-col">
            {pins.map((p) => <PlaceRow key={p.kind + '/' + p.id} place={p} onNavigate={onNavigate} />)}
          </div>
        ) : <p className={PLACE_EMPTY}>{PINS_EMPTY}</p>}
      </section>
      <section aria-label="Recent" aria-busy={hold ? true : undefined} className="mt-1.5" {...replayMask}>
        <Label>Recent</Label>
        {hold ? <PlaceHold rows={hold.recents} empty={RECENTS_EMPTY} /> : recents.length ? (
          <div className="flex flex-col">
            {recents.map((p) => <PlaceRow key={p.kind + '/' + p.id} place={p} onNavigate={onNavigate} />)}
          </div>
        ) : <p className={PLACE_EMPTY}>{RECENTS_EMPTY}</p>}
      </section>
    </>
  )
}

/** Pinned and Recent on the rail, in the same place: after Products. */
function RailPlaces({ steady }: { steady?: boolean }) {
  return useDeploymentsNav() || steady ? <RailPlaceLinks /> : null
}

function RailPlaceLinks() {
  const { ready, hold, pins, recents } = usePlaces()
  if (!ready) return null
  if (hold) {
    const rows = hold.pins + hold.recents
    return rows ? (
      <>
        <hr className="my-1 w-6 shrink-0 border-0 border-t border-[var(--es-edge)]" />
        {Array.from({ length: rows }, (_, i) => (
          <span key={i} aria-hidden className={cn(RAIL_BTN, 'pointer-events-none')}>
            <span className="size-[18px] rounded-[5px] bg-[var(--es-skel)]" />
          </span>
        ))}
      </>
    ) : null
  }
  const places = [...pins, ...recents.filter((r) => !pins.some((p) => p.kind === r.kind && p.id === r.id))]
  if (!places.length) return null
  return (
    <>
      <hr className="my-1 w-6 shrink-0 border-0 border-t border-[var(--es-edge)]" />
      {places.map((place) => (
        <HoverPanel key={place.kind + '/' + place.id} sideOffset={8}
          panel={<span className="font-head text-base font-semibold text-brand-main-50" {...replayMask}>{place.name}
            {place.suffix && <span className="font-normal text-brand-main-400"> {place.suffix}</span>}</span>}>
          <Link to={place.to as never} className={RAIL_BTN} {...replayMask}>
            <span className="sr-only">{place.name}{place.suffix ? ' ' + place.suffix : ''}{place.tone === 'bad' ? ', needs you' : ''}</span>
            <span aria-hidden className="relative grid place-items-center">
              <PlaceMark mark={place.mark} project={place.kind === 'project'} size={18} />
              {place.tone && (
                <span className={cn('absolute -right-1 -top-1 size-[7px] rounded-full shadow-[0_0_0_2px_var(--color-brand-main-950)] light:shadow-[0_0_0_2px_var(--color-brand-main-900)]',
                  place.tone === 'bad' ? 'bg-[var(--es-bad)]' : 'bg-[var(--es-warn)]')} />
              )}
            </span>
          </Link>
        </HoverPanel>
      ))}
    </>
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
              {product.id === 'deployments' && <DeploymentsCount href={page.href} />}
            </RowLink>
          )
        })}
      </div>
    </div>
  )
}

/**
 * The open Deployments product lists its pages under its row, each with
 * its count, so the frame needs no tabs on a wide screen.
 */
function DeploymentsPages({ product, nav, onNavigate }: { product: Product; nav: ConsoleNav; onNavigate?: () => void }) {
  const counts = useDeploymentsNavCounts()
  return (
    <div className="flex flex-col gap-1 pt-1">
      {product.pages.map((page) => {
        const on = nav.tab?.href === page.href
        return (
          <RowLink key={page.href} to={page.href} on={on} onNavigate={onNavigate} className="h-7 pl-[30px] text-[13px] max-md:h-10 max-md:text-base">
            <Iconify.Icon icon={page.icon} aria-hidden
              className={cn('size-[15px] shrink-0', on ? 'text-brand-main-50' : 'text-brand-main-400')} />
            <span className="min-w-0 flex-1 truncate">{page.label}</span>
            <NavCount count={deploymentsPageCount(page.href, counts.data)} />
          </RowLink>
        )
      })}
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
  const icon = <RowIcon Icon={product.Icon} on={on} />
  if (product.id === 'deployments' && on && !touch) {
    return (
      <div className="flex flex-col">
        <RowLink to={product.pages[0].href} on={nav.tab?.href === product.pages[0].href} onNavigate={onNavigate}>
          {icon}
          <span className="min-w-0 flex-1 truncate">{product.label}</span>
        </RowLink>
        <DeploymentsPages product={{ ...product, pages: product.pages.slice(1) }} nav={nav} onNavigate={onNavigate} />
      </div>
    )
  }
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
                {product.id === 'deployments' && <DeploymentsCount href={page.href} />}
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
      {product.id === 'deployments' && <DeploymentsCount href="/deployments" />}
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

function DeploymentsCount({ href }: { href: string }) {
  const counts = useDeploymentsNavCounts()
  return <NavCount count={deploymentsPageCount(href, counts.data)} />
}

/* ── Expanded sidebar ───────────────────────────────────────────────────── */

/** One box for asking the assistant and jumping to a page (⌘K). */
function AskBox({ onAsk, project, disabled }: { onAsk: () => void; project?: string; disabled?: boolean }) {
  const Icon = project ? Search : Sparkles
  return (
    <button
      type="button"
      onClick={onAsk}
      disabled={disabled}
      aria-keyshortcuts={project ? '/ Meta+K Control+K' : 'Meta+K'}
      className="es-control mb-3.5 flex h-8 w-full shrink-0 items-center gap-2.5 rounded-md px-2 text-sm text-brand-main-400 outline-none transition-colors hover:text-brand-main-200 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] max-md:h-10 max-md:text-base"
    >
      <Icon aria-hidden className="size-4 shrink-0 text-brand-main-300" />
      <span className="min-w-0 flex-1 truncate text-left" {...(project && replayMask)}>
        {project ? 'Find in ' + project : 'Ask or go to…'}
      </span>
      <kbd className="hidden font-mono text-[11px] text-brand-main-400 md:inline">
        {project ? '/' : '⌘K'}
      </kbd>
    </button>
  )
}

const LINK_LIST = '-mx-2.5 flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto px-2.5 pb-4 scrollbar-hide [mask-image:linear-gradient(to_bottom,black_calc(100%-1.5rem),transparent)]'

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
  const info = useHostingInfo()
  const run = useContext(NavigationAction)
  const find = info?.start ?? onAsk
  return (
    <nav aria-label="Main"
      className="flex h-full min-h-0 w-[var(--es-sidebar-drag-w,var(--es-sidebar-w,15rem))] flex-col px-2.5 pb-2.5 pt-1.5 max-md:w-full"
    >
      {info?.project || info?.pendingProject ? (
        <>
          <RowLink to="/hosting" className="shrink-0" onNavigate={onNavigate}>
            <RowIcon Icon={ArrowLeft} />
            <span className="min-w-0 flex-1 truncate">All projects</span>
          </RowLink>
          <AskBox project={info.name} disabled={info.pendingProject} onAsk={() => run(find)} />
          <ProjectLinks nav={nav} onNavigate={onNavigate} />
        </>
      ) : (
        <>
          <AskBox onAsk={onAsk} />
          <MainLinks nav={nav} touch={touch} onNavigate={onNavigate} />
        </>
      )}
    </nav>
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
      {/* Products come first so they never move: everything that grows,
          shrinks or comes and goes (your stack, chats, the assistant) sits
          below them. */}
      <div className={LINK_LIST}>
        <section aria-label="Products" aria-busy={nav.hold !== undefined ? true : undefined}>
          <Label>Products</Label>
          <div className="flex flex-col">
            {nav.products.slice(0, nav.hold).map((p) => (
              <ProductRow
                key={p.id}
                product={p}
                nav={nav}
                dim={agentListed && p.id === 'agents'}
                touch={touch}
                onNavigate={onNavigate}
              />
            ))}
            {nav.hold !== undefined && nav.products.slice(nav.hold).map((p, i) => <HoldRow key={p.id} i={i} />)}
          </div>
        </section>
        <PlacesSection onNavigate={onNavigate} steady={nav.places} />
        {nav.inChat ? (
          <section aria-label="Chats" {...replayMask}>
            <ChatSessionsList />
          </section>
        ) : (
          <StackSection nav={nav} touch={touch} onNavigate={onNavigate} />
        )}
      </div>
      <AssistantSection touch={touch} onNavigate={onNavigate} />
      <ProductRow
        product={nav.settings}
        nav={nav}
        touch={touch}
        onNavigate={onNavigate}
      />
    </>
  )
}

function ProjectLinks({ nav, rail = false, onNavigate }: {
  nav: ConsoleNav
  rail?: boolean
  onNavigate?: () => void
}) {
  const info = useHostingInfo()
  const run = useContext(NavigationAction)
  const [closed, setClosed] = useState<Record<string, boolean>>({})
  if (!info?.project && !info?.pendingProject) return null
  const groups = hostingGroups([...nav.products, nav.settings], info)
  const project = info.project
  const section = info.active ?? 'overview'
  return (
    <div aria-busy={info.pendingProject} className={rail ? 'flex min-h-0 flex-1 flex-col items-center gap-1 overflow-y-auto scrollbar-hide' : LINK_LIST}>
      {groups.map(({ name, links }) => (
        <section key={name} aria-label={name || undefined}>
          {name && (rail
            ? <hr className="mx-auto mb-1 w-6 border-0 border-t border-[var(--es-edge)]" />
            : <Label>
                <button type="button" className="flex w-full items-center gap-1 rounded-sm text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]" aria-expanded={!closed[name]}
                  onClick={() => setClosed({ ...closed, [name]: !closed[name] })}>
                  {name}{closed[name] && <ChevronRight aria-hidden className="size-3.5" />}
                </button>
              </Label>)}
          <div className={rail ? 'flex flex-col gap-1' : 'flex flex-col gap-px'}>
            {links.map(({ Icon, label, href, picker, page, count, disabled, instance, action }) => {
              const on = section === 'overview' ? href === '/hosting' : (picker ?? page) === section
              if (!rail && closed[name] && !on) return null
              const content = (
                <>
                  {rail ? <Icon aria-hidden className="size-4.5" /> : <RowIcon Icon={Icon} on={on} />}
                  <span className={rail ? 'sr-only' : 'min-w-0 flex-1 truncate'}>{label}</span>
                  {!rail && !!count && <span className="text-xs tabular-nums text-brand-main-400">{count}</span>}
                  {disabled && <span className={rail ? 'sr-only' : 'shrink-0 text-xs text-brand-main-400'}>{disabled}</span>}
                  {instance && <span className="sr-only"> (instance)</span>}
                </>
              )
              const inactive = !project || !!disabled
              const className = rail
                ? cn(RAIL_BTN, inactive ? 'cursor-default hover:bg-transparent hover:text-brand-main-400' : on && ROW_ON)
                : rowClass(on, inactive)
              const item = inactive || action ? (
                <button type="button" disabled={inactive} className={className} onClick={() => run(action)}>
                  {content}
                </button>
              ) : picker ? (
                <HostingPicker picker={picker} choices={info[picker] ?? []} className={className} active={on} onNavigate={onNavigate}>
                  {content}
                </HostingPicker>
              ) : instance ? (
                <Link to={href as never} className={className} onClick={onNavigate} title={label + ' for this instance'}>
                  {content}
                </Link>
              ) : page === 'usage' ? (
                <Link to="/hosting/$project/usage" params={{ project: project.slug }}
                  aria-current={on ? 'page' : undefined} className={className} onClick={onNavigate}>
                  {content}
                </Link>
              ) : (
                <Link to="/hosting/$project/production" params={{ project: project.slug }} activeOptions={{ exact: true }}
                  aria-current={on ? 'page' : undefined} className={className} onClick={onNavigate}>
                  {content}
                </Link>
              )
              return rail
                ? <HoverPanel key={label} panel={disabled ? label + ' · ' + disabled : label} sideOffset={8}>{item}</HoverPanel>
                : <Fragment key={label}>{item}</Fragment>
            })}
          </div>
        </section>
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
  // Below Products, as in the expanded sidebar: a rule above, not below.
  return (
    <>
      <hr className="my-1 w-6 shrink-0 border-0 border-t border-[var(--es-edge)]" />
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
  const info = useHostingInfo()
  const project = info?.project || info?.pendingProject
  const find = project ? 'Find in ' + info.name : 'Ask or go to'
  return (
    <nav
      aria-label="Main"
      className="flex h-full min-h-0 w-[var(--es-sidebar-drag-w,3.5rem)] flex-col items-center gap-1 pb-2.5 pt-0.5"
    >
      {project && (
        <HoverPanel panel="All projects" sideOffset={8}>
          <Link to="/hosting" className={RAIL_BTN}>
            <span className="sr-only">All projects</span>
            <ArrowLeft aria-hidden className="size-4.5" />
          </Link>
        </HoverPanel>
      )}
      <HoverPanel
        panel={
          <span className="font-head text-base font-semibold text-brand-main-50">
            <span {...(project && replayMask)}>{find}</span>{' '}
            <kbd className="font-mono text-xs text-brand-main-400">⌘K</kbd>
          </span>
        }
        sideOffset={8}
      >
        <button
          type="button"
          disabled={info?.pendingProject}
          onClick={project ? info.start ?? onAsk : onAsk}
          aria-keyshortcuts={project ? '/ Meta+K Control+K' : 'Meta+K'}
          className={cn(RAIL_BTN, 'es-control')}
        >
          <span className="sr-only" {...(project && replayMask)}>{find}</span>
          {project ? <Search aria-hidden className="size-4.5" /> : <Sparkles aria-hidden className="size-4.5" />}
        </button>
      </HoverPanel>
      {project ? <ProjectLinks nav={nav} rail /> : <MainRailLinks nav={nav} />}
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
      <div className="flex min-h-0 flex-1 flex-col items-center gap-1 overflow-y-auto scrollbar-hide">
        {nav.products.slice(0, nav.hold).map((p) => (
          <RailProduct
            key={p.id}
            product={p}
            nav={nav}
            dim={agentListed && p.id === 'agents'}
          />
        ))}
        {nav.hold !== undefined && nav.products.slice(nav.hold).map((p) => (
          <span key={p.id} aria-hidden className={cn(RAIL_BTN, 'pointer-events-none')}>
            <span className="size-[18px] rounded-[5px] bg-[var(--es-skel)]" />
          </span>
        ))}
        <RailPlaces steady={nav.places} />
        <RailStack nav={nav} />
      </div>
      <RailAssistant />
      <RailProduct product={nav.settings} nav={nav} />
    </>
  )
}
