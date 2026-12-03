/**
 * The admin sidebar: Assistant, Products, then Settings. Every row is one
 * line; the detail opens in a panel beside it on hover or focus, and the open
 * product's pages are the tabs at the top of the frame. Collapsed, the same
 * items become a 56px rail with the same panels. On a phone it is a drawer,
 * where a tap opens the detail in place.
 */
import { useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { Iconify } from '@everstack/ui/icons'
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
  type AssistantAction,
  type AssistantItem,
  type Tone,
} from './signals'
import type { ConsoleNav } from './use-console-nav'

/* ── Pieces ─────────────────────────────────────────────────────────────── */

export const ROW =
  'group flex h-8 w-full min-w-0 items-center gap-2.5 rounded-md px-2 text-left text-sm outline-none transition-colors duration-150 focus-visible:ring-2 focus-visible:ring-brand-secondary-500/50 max-md:h-10 max-md:text-base'
export const ROW_IDLE =
  'text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50 active:bg-[var(--es-press)]'
export const ROW_ON = 'bg-[var(--es-press)] font-medium text-brand-main-50'
export const LABEL =
  'flex h-7 items-end gap-2 px-2 pb-1 text-xs text-brand-main-400'
export const RAIL_BTN =
  'relative grid size-9 shrink-0 place-items-center rounded-md text-brand-main-400 outline-none transition-colors duration-150 hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-brand-secondary-500/50'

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
  on,
  className,
  children,
  onNavigate,
}: {
  to?: string
  search?: Record<string, unknown>
  href?: string
  onSelect?: () => void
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
    <button type="button" className={cls} onClick={onSelect}>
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
        size === 'sm' ? 'size-5' : 'size-6',
      )}
    >
      <Iconify.Icon
        icon={icon}
        className={size === 'sm' ? 'size-3' : 'size-3.5'}
      />
    </span>
  )
}

function Dot({ tone }: { tone: 'bad' | 'warn' }) {
  return (
    <span
      aria-hidden
      className={cn(
        'size-1.5 shrink-0 rounded-full',
        tone === 'bad' ? 'bg-[var(--es-bad)]' : 'bg-[var(--es-warn)]',
      )}
    />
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
              className="ml-auto rounded px-1.5 py-1 text-xs text-brand-main-400 outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-brand-secondary-500/50"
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
      {item.critical && <Dot tone={item.tone === 'bad' ? 'bad' : 'warn'} />}
      {touch && (
        <Iconify.Icon
          icon="lucide:chevron-down"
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
            <span className="font-mono">{total}</span>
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
            <RowLink key={page.href} to={page.href} on={on}>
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
  touch,
  onNavigate,
}: {
  product: Product
  nav: ConsoleNav
  touch: boolean
  onNavigate?: () => void
}) {
  const on = nav.current?.id === product.id
  const [open, setOpen] = useState(on)
  const icon = (
    <Iconify.Icon
      icon={product.icon}
      className={cn(
        'size-4 shrink-0',
        on ? 'text-brand-main-50' : 'text-brand-main-400',
      )}
    />
  )
  if (touch && product.pages.length > 1) {
    return (
      <div>
        <RowLink on={on} onSelect={() => setOpen((o) => !o)}>
          {icon}
          <span className="min-w-0 flex-1 truncate">{product.label}</span>
          <Iconify.Icon
            icon="lucide:chevron-down"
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
                to={page.href}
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

export function ExpandedSidebar({
  nav,
  touch = false,
  onNavigate,
}: {
  nav: ConsoleNav
  touch?: boolean
  onNavigate?: () => void
}) {
  return (
    <nav
      aria-label="Main"
      className="flex h-full min-h-0 w-60 flex-col px-2.5 pb-2.5 pt-0.5 max-md:w-full"
    >
      <RowLink
        to="/chat"
        on={nav.inChat}
        onNavigate={onNavigate}
        className="shrink-0"
      >
        <Iconify.Icon
          icon="lucide:message-circle"
          className={cn(
            'size-4 shrink-0',
            nav.inChat ? 'text-brand-main-50' : 'text-brand-main-400',
          )}
        />
        <span className="min-w-0 flex-1 truncate">Chat</span>
      </RowLink>
      <div className="-mx-2.5 flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto px-2.5 pb-4 scrollbar-hide [mask-image:linear-gradient(to_bottom,black_calc(100%-1.5rem),transparent)]">
        <AssistantSection touch={touch} onNavigate={onNavigate} />
        {nav.inChat && (
          <section
            aria-label="Chats"
            className="flex min-h-48 flex-col"
            {...replayMask}
          >
            <ChatSessionsList />
          </section>
        )}
        <section aria-label="Products">
          <Label>Products</Label>
          <div className="flex flex-col gap-px">
            {nav.products.map((p) => (
              <ProductRow
                key={p.id}
                product={p}
                nav={nav}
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
    </nav>
  )
}

/* ── Rail ───────────────────────────────────────────────────────────────── */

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
        <Iconify.Icon icon="lucide:bell" className="size-4.5" />
        <span
          aria-hidden
          className={cn(
            'absolute right-0.5 top-0.5 grid h-4 min-w-4 place-items-center rounded-full px-1 text-xs leading-none font-semibold',
            urgent
              ? 'bg-[var(--es-bad)] text-brand-main-950'
              : 'bg-brand-secondary-500 text-white',
          )}
        >
          {shown.length}
        </span>
      </button>
    </HoverPanel>
  )
}

function RailProduct({ product, nav }: { product: Product; nav: ConsoleNav }) {
  const on = nav.current?.id === product.id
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
          on && 'bg-[var(--es-press)] text-brand-main-50',
        )}
      >
        <span className="sr-only">{product.label}</span>
        <Iconify.Icon icon={product.icon} className="size-4.5" />
      </Link>
    </HoverPanel>
  )
}

export function RailSidebar({ nav }: { nav: ConsoleNav }) {
  return (
    <nav
      aria-label="Main"
      className="flex h-full min-h-0 w-14 flex-col items-center gap-1 pb-2.5 pt-0.5"
    >
      <HoverPanel
        panel={
          <span className="font-head text-base font-semibold text-brand-main-50">
            Chat
          </span>
        }
        sideOffset={8}
      >
        <Link
          to="/chat"
          search={{ session: undefined, model: undefined }}
          aria-current={nav.inChat ? 'page' : undefined}
          className={cn(
            RAIL_BTN,
            nav.inChat && 'bg-[var(--es-press)] text-brand-main-50',
          )}
        >
          <span className="sr-only">Chat</span>
          <Iconify.Icon icon="lucide:message-circle" className="size-4.5" />
        </Link>
      </HoverPanel>
      <RailAssistant />
      <hr className="my-1 w-6 border-0 border-t border-[var(--es-edge)]" />
      <div className="flex min-h-0 flex-1 flex-col items-center gap-1 overflow-y-auto scrollbar-hide">
        {nav.products.map((p) => (
          <RailProduct key={p.id} product={p} nav={nav} />
        ))}
      </div>
      <RailProduct product={nav.settings} nav={nav} />
    </nav>
  )
}
