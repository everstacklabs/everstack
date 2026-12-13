/**
 * The quiet controls of a page's toolbar row, shared by every product:
 *
 * - QuietIconButton: an icon-only action with a tooltip (Refresh).
 * - OverflowMenu: the "..." menu for rare actions (Export, Graphs, Seed).
 * - FilterMenu + FilterChips: one "Filter" button whose menu lists each
 *   dimension's values, and one removable chip per active filter.
 * - ToolbarSearch: a quiet search field that writes after a pause.
 * - DetailHeading: a detail page's way back to its list, and its title.
 *
 * The row's layout: views at the left (PageViews), these at the right, and
 * only the page's primary action is a filled button. A default is never a
 * control: an unset filter is not drawn, only a set one, as a chip.
 */
import { forwardRef, useEffect, useRef, useState, type ComponentPropsWithoutRef, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Link } from '@tanstack/react-router'
import { ArrowLeft, Check, ListFilter, MoreHorizontal, Plus, Search, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { replayMask } from '@/lib/replay-privacy'

const {
  Button,
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
  Tooltip,
  TooltipProvider,
} = ui

/** A square, borderless icon button: the row's secondary actions. */
export const QUIET_ICON_BUTTON =
  'inline-grid size-7 shrink-0 place-items-center rounded-md text-brand-main-400 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:pointer-events-none disabled:opacity-50 data-[state=open]:bg-[var(--es-press)] data-[state=open]:text-brand-main-50'

/** A borderless text button with an icon: Filter. */
export const QUIET_BUTTON =
  'inline-flex h-7 shrink-0 items-center gap-1.5 whitespace-nowrap rounded-md px-2 text-[13px] text-brand-main-300 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:pointer-events-none disabled:opacity-50 data-[state=open]:bg-[var(--es-press)] data-[state=open]:text-brand-main-50 [&_svg]:size-3.5 [&_svg]:shrink-0 [&_svg]:text-brand-main-400'

/** A menu row's trailing number: a value's count, a submenu's choice. */
const MENU_META = 'ml-auto pl-4 font-mono text-[11px] tabular-nums text-brand-main-450'

/** A thin rule between groups of controls in a row. */
export function ToolbarDivider() {
  return <span aria-hidden className="mx-1 h-4 w-px shrink-0 bg-[var(--es-edge-strong)]" />
}

// ─── Icon button ─────────────────────────────────────────────────────

type QuietIconButtonProps = Omit<ComponentPropsWithoutRef<'button'>, 'children'> & {
  /** The accessible name; a literal, since session replay records it. */
  label: string
  icon: ReactNode
  /** What the tooltip says, when it says more than the label (last updated). */
  tooltip?: ReactNode
  /** Draws the button held down (a toggle that is on). */
  pressed?: boolean
}

/** An icon-only action. Its tooltip names it; `tooltip` can say more. */
export const QuietIconButton = forwardRef<HTMLButtonElement, QuietIconButtonProps>(function QuietIconButton(
  { label, icon, tooltip, pressed, className, ...rest },
  ref,
) {
  return (
    <TooltipProvider>
      <Tooltip content={tooltip ?? label}>
        <button
          ref={ref}
          type="button"
          aria-label={label}
          aria-pressed={pressed}
          className={cn(
            QUIET_ICON_BUTTON,
            pressed && 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]',
            className,
          )}
          {...rest}
        >
          {icon}
        </button>
      </Tooltip>
    </TooltipProvider>
  )
})

// ─── Primary action ──────────────────────────────────────────────────

/**
 * The row's one primary action (Create alert rule). Below xl in compact rows,
 * or on a phone elsewhere, it folds to an icon-only button the height of
 * the quiet controls, named by its
 * tooltip, so the views and controls keep one line.
 */
export function PrimaryAction({
  label,
  onClick,
  icon,
  variant = 'default',
  disabled,
  className,
  children,
  compact = false,
}: {
  /** The accessible name and tooltip when folded; a literal, since session replay records it. */
  label: string
  onClick: () => void
  /** The folded button's mark; a plus by default. */
  icon?: ReactNode
  variant?: string
  disabled?: boolean
  className?: string
  /** The full button's content, when it is more than the label. */
  children?: ReactNode
  /** Give product tabs room by folding the label below xl. */
  compact?: boolean
}) {
  return (
    <>
      <Button variant={variant} onClick={onClick} disabled={disabled} data-tab-primary="full" className={cn('h-7', compact ? 'max-xl:hidden' : 'max-md:hidden', className)}>
        {children ?? label}
      </Button>
      <TooltipProvider>
        <Tooltip content={label}>
          <Button
            variant={variant}
            onClick={onClick}
            disabled={disabled}
            aria-label={label}
            data-tab-primary="icon"
            className={cn('size-7 shrink-0 p-0 [&_svg]:size-4', compact ? 'xl:hidden' : 'md:hidden')}
          >
            {icon ?? <Plus aria-hidden />}
          </Button>
        </Tooltip>
      </TooltipProvider>
    </>
  )
}

// ─── Overflow menu ───────────────────────────────────────────────────

export type OverflowAction = {
  key: string
  label: string
  icon?: ReactNode
  onSelect: () => void
  disabled?: boolean
}

/**
 * The row's "..." menu: actions too rare for a button of their own. `actions`
 * covers plain items; `children` adds anything richer (a Graphs submenu) after
 * them. Draws nothing when it would be empty.
 */
export function OverflowMenu({
  actions = [],
  children,
  label = 'More actions',
}: {
  actions?: Array<OverflowAction | 'separator'>
  children?: ReactNode
  label?: string
}) {
  const items = actions.filter((a, i) => a !== 'separator' || (i > 0 && i < actions.length - 1))
  if (items.length === 0 && !children) return null
  return (
    <TooltipProvider>
      <DropdownMenu>
        <Tooltip content={label}>
          <DropdownMenuTrigger asChild>
            <button type="button" aria-label={label} className={QUIET_ICON_BUTTON}>
              <MoreHorizontal className="size-4" />
            </button>
          </DropdownMenuTrigger>
        </Tooltip>
        <DropdownMenuContent align="end" sideOffset={6} className="min-w-48">
          {items.map((a, i) =>
            a === 'separator' ? (
              <DropdownMenuSeparator key={`sep-${i}`} />
            ) : (
              <DropdownMenuItem key={a.key} disabled={a.disabled} onSelect={a.onSelect} className="gap-2 text-[13px]">
                {a.icon && <span className="text-brand-main-400 [&_svg]:size-3.5">{a.icon}</span>}
                {a.label}
              </DropdownMenuItem>
            ),
          )}
          {items.length > 0 && children && <DropdownMenuSeparator />}
          {children}
        </DropdownMenuContent>
      </DropdownMenu>
    </TooltipProvider>
  )
}

/** A checklist submenu for the overflow menu: which graphs are drawn. */
export function OverflowChecklist({
  label,
  items,
  onToggle,
}: {
  label: string
  items: Array<{ id: string; label: string; checked: boolean }>
  onToggle: (id: string, checked: boolean) => void
}) {
  const on = items.filter((i) => i.checked).length
  return (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger className="text-[13px]">
        {label}
        <span className={MENU_META}>
          {on}/{items.length}
        </span>
      </DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="max-h-[min(22rem,var(--radix-dropdown-menu-content-available-height))] min-w-56 overflow-y-auto">
        {items.map((item) => (
          <DropdownMenuItem
            key={item.id}
            // Keep the menu open: several graphs are usually toggled at once.
            onSelect={(e) => {
              e.preventDefault()
              onToggle(item.id, !item.checked)
            }}
            className="gap-2 text-[13px]"
          >
            <Check className={cn('size-3.5', item.checked ? 'text-brand-main-50' : 'invisible')} />
            {item.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  )
}

// ─── Filters ─────────────────────────────────────────────────────────

export type FilterOption = {
  value: string
  label: string
  /** How many rows have this value, when it is cheap to know. */
  count?: number
}

/** One dimension a page can narrow by: Agent, Environment, Category. */
export type FilterDimension = {
  key: string
  /** The dimension's name, as the chip and the menu say it: "Agent". */
  label: string
  /** The active value, or undefined when the page is not narrowed by it. */
  value: string | undefined
  /** The values the data has, in the order to list them. */
  options: FilterOption[]
  loading?: boolean
  onChange: (value: string | undefined) => void
}

export function activeFilterDimensions(dimensions: FilterDimension[]): FilterDimension[] {
  return dimensions.filter((d) => d.value !== undefined && d.value !== '')
}

function valueLabel(d: FilterDimension): string {
  return d.options.find((o) => o.value === d.value)?.label ?? d.value ?? ''
}

function FilterValues({ dimension }: { dimension: FilterDimension }) {
  if (dimension.loading && dimension.options.length === 0) {
    return <DropdownMenuItem disabled className="text-[13px]">Loading values...</DropdownMenuItem>
  }
  if (dimension.options.length === 0) {
    return (
      <DropdownMenuItem disabled className="text-[13px]">
        No values in this view
      </DropdownMenuItem>
    )
  }
  return (
    <div {...replayMask}>
      {dimension.options.map((o) => {
        const on = o.value === dimension.value
        return (
          <DropdownMenuItem
            key={o.value}
            // Picking the active value again clears it.
            onSelect={() => dimension.onChange(on ? undefined : o.value)}
            className="gap-2 text-[13px]"
          >
            <Check className={cn('size-3.5 shrink-0', on ? 'text-brand-main-50' : 'invisible')} />
            <span className="min-w-0 truncate">{o.label}</span>
            {o.count !== undefined && <span className={MENU_META}>{o.count.toLocaleString()}</span>}
          </DropdownMenuItem>
        )
      })}
    </div>
  )
}

/**
 * The row's one Filter button. Its menu lists each dimension's values (with a
 * submenu per dimension when there are several); the button counts the
 * active filters. Draws nothing when the page has no dimensions to offer.
 */
export function FilterMenu({
  dimensions,
  label = 'Filter',
  compact = false,
  onClearAll,
}: {
  dimensions: FilterDimension[]
  label?: string
  compact?: boolean
  /** Clear several URL-backed dimensions in a single navigation. */
  onClearAll?: () => void
}) {
  if (dimensions.length === 0) return null
  const active = activeFilterDimensions(dimensions)
  const single = dimensions.length === 1 ? dimensions[0] : undefined
  return (
    <TooltipProvider>
      <DropdownMenu>
        <Tooltip content={active.length > 0 ? `${active.length} filter${active.length === 1 ? '' : 's'} on` : 'Narrow this page'}>
          <DropdownMenuTrigger asChild>
            <button
              type="button"
              className={cn(QUIET_BUTTON, active.length > 0 && 'bg-[var(--es-press)] text-brand-main-50')}
            >
              <ListFilter />
              <span data-tab-label className={compact ? 'max-xl:sr-only' : undefined}>
                {label}
              </span>
              {active.length > 0 && (
                <span className="shrink-0 font-mono text-[11px] tabular-nums text-brand-main-200">
                  {active.length}<span className="sr-only"> active</span>
                </span>
              )}
            </button>
          </DropdownMenuTrigger>
        </Tooltip>
        <DropdownMenuContent
          align="end"
          sideOffset={6}
          className="max-h-[min(24rem,var(--radix-dropdown-menu-content-available-height))] min-w-56"
        >
          {single ? (
            <>
              <DropdownMenuLabel className="text-xs font-normal text-brand-main-400">{single.label}</DropdownMenuLabel>
              <FilterValues dimension={single} />
            </>
          ) : (
            dimensions.map((d) => (
              <DropdownMenuSub key={d.key}>
                <DropdownMenuSubTrigger className="text-[13px]">
                  {d.label}
                  {d.value && (
                    <span className={cn(MENU_META, 'max-w-32 truncate font-sans text-brand-main-200')} {...replayMask}>
                      {valueLabel(d)}
                    </span>
                  )}
                </DropdownMenuSubTrigger>
                <DropdownMenuSubContent className="max-h-[min(22rem,var(--radix-dropdown-menu-content-available-height))] min-w-56 overflow-y-auto">
                  <FilterValues dimension={d} />
                </DropdownMenuSubContent>
              </DropdownMenuSub>
            ))
          )}
          {active.length > 0 && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                onSelect={onClearAll ?? (() => active.forEach((d) => d.onChange(undefined)))}
                className="text-[13px] text-brand-main-300"
              >
                Clear filters
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
    </TooltipProvider>
  )
}

/**
 * The active filters, one removable chip each ("Agent: checkout-bot x").
 * Draws nothing while no filter is on, so it never adds an empty band.
 */
export function FilterChips({
  dimensions,
  onClearAll,
  className,
}: {
  dimensions: FilterDimension[]
  /** Clears every filter at once; offered once two or more are on. */
  onClearAll?: () => void
  className?: string
}) {
  const active = activeFilterDimensions(dimensions)
  if (active.length === 0) return null
  return (
    <div className={cn('flex min-w-0 flex-wrap items-center gap-1.5', className)}>
      {active.map((d) => (
        <span
          key={d.key}
          className="inline-flex h-6 max-w-72 min-w-0 shrink-0 items-center gap-1 rounded-[5px] bg-[var(--es-control-bg)] pl-2 text-xs text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]"
        >
          <span className="shrink-0 text-brand-main-400">{d.label}:</span>
          <span className="min-w-0 truncate text-brand-main-50" {...replayMask}>
            {valueLabel(d)}
          </span>
          <button
            type="button"
            aria-label="Remove filter"
            onClick={() => d.onChange(undefined)}
            className="grid h-full w-6 shrink-0 place-items-center rounded-r-[5px] text-brand-main-400 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
          >
            <X className="size-3" />
          </button>
        </span>
      ))}
      {active.length > 1 && (
        <button
          type="button"
          onClick={onClearAll ?? (() => active.forEach((d) => d.onChange(undefined)))}
          className="h-6 rounded-md px-1.5 text-xs text-brand-main-400 outline-none transition-colors hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
        >
          Clear all
        </button>
      )}
    </div>
  )
}

// ─── Search ──────────────────────────────────────────────────────────

/**
 * A quiet search field for a list the page can search. It writes after a
 * short pause and follows the value when it changes elsewhere (Back).
 */
export function ToolbarSearch({
  value,
  onChange,
  placeholder,
  label,
  compact = false,
  className,
}: {
  value: string
  onChange: (value: string) => void
  placeholder: string
  compact?: boolean
  /** The accessible name; a literal, since session replay records it. */
  label: string
  className?: string
}) {
  const [draft, setDraft] = useState(value)
  const last = useRef(value)
  useEffect(() => {
    if (value !== last.current) {
      last.current = value
      setDraft(value)
    }
  }, [value])
  useEffect(() => {
    if (draft === last.current) return
    const id = window.setTimeout(() => {
      last.current = draft
      onChange(draft)
    }, 250)
    return () => window.clearTimeout(id)
  }, [draft, onChange])
  return (
    <div
      data-tab-search
      className={cn(
        'group flex h-7 w-56 min-w-0 items-center gap-2 rounded-md pr-0.5 pl-2 text-brand-main-450 transition-colors focus-within:bg-[var(--es-hover)] hover:bg-[var(--es-hover)]',
        compact &&
          'relative w-44 bg-[var(--es-hover)] text-brand-main-300 focus-within:ring-2 focus-within:ring-[var(--es-focus)] max-xl:w-7 max-xl:focus-within:w-28 max-xl:has-[button]:w-28',
        className,
      )}
    >
      <Search
        className={cn('size-3.5 shrink-0', compact && 'pointer-events-none max-xl:absolute max-xl:left-2')}
        aria-hidden
      />
      <input
        value={draft}
        onChange={(e) => setDraft(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Escape') e.currentTarget.blur()
        }}
        placeholder={placeholder}
        aria-label={label}
        className={cn(
          'h-full min-w-0 flex-1 bg-transparent text-[13px] text-brand-main-50 outline-none',
          compact
            ? 'placeholder:text-brand-main-200 max-xl:-ml-2 max-xl:pl-7 max-xl:cursor-pointer max-xl:focus:cursor-text'
            : 'placeholder:text-brand-main-450',
        )}
      />
      {draft && (
        <button
          type="button"
          aria-label="Clear search"
          onClick={() => setDraft('')}
          className={cn(QUIET_ICON_BUTTON, 'size-6')}
        >
          <X className="size-3.5" />
        </button>
      )}
    </div>
  )
}

// ─── Detail pages ────────────────────────────────────────────────────

/**
 * The start of a detail page's row: a quiet link back to its list, then
 * what the page is about. Ids and names are customer data, so the title
 * and its meta are masked in session replay.
 */
export function DetailHeading({
  backTo,
  backSearch,
  backLabel,
  title,
  meta,
  mono = false,
}: {
  /** The list's path, e.g. "/observability/sessions". */
  backTo: string
  /** The list's search to return to, when the detail page carries it. */
  backSearch?: Record<string, unknown>
  /** The list's name: "Sessions". */
  backLabel: string
  title: ReactNode
  /** A short, muted line after the title. */
  meta?: ReactNode
  /** Ids read better in mono. */
  mono?: boolean
}) {
  return (
    <div className="flex min-w-0 items-center gap-1">
      <Link to={backTo as never} search={backSearch as never} className={cn(QUIET_BUTTON, 'focus-visible:ring-inset')}>
        <ArrowLeft />
        {backLabel}
      </Link>
      <ToolbarDivider />
      <h1
        className={cn('min-w-0 truncate px-1 text-[13px] font-medium text-brand-main-50', mono && 'font-mono')}
        {...replayMask}
      >
        {title}
      </h1>
      {meta && (
        <span className="hidden min-w-0 truncate text-xs text-brand-main-400 sm:inline" {...replayMask}>
          {meta}
        </span>
      )}
    </div>
  )
}
