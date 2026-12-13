/**
 * The console's row style for lists of rules and records: a section card
 * holding a divided list, each row a square mark, a sentence with its
 * muted detail line, and a quiet trailing control. First built for the
 * cloud app's Access Controls; shared so the admin console reads the same.
 *
 * The `es-*` utilities here come from console-look.css, which this package's
 * own stylesheet does not build. Apps that use these pieces add this folder
 * as a Tailwind `@source` next to their console-look import.
 */
import type { ReactNode } from 'react'
import { Icon } from '@iconify/react'
import { cn } from '../../lib/utils.js'
import { Button } from '../ui/button.js'
import { Tooltip, TooltipProvider } from '../ui/tooltip.js'

export * from './sub-tabs.js'

/** A section's title. */
export const SECTION_TITLE_CLASS = 'text-base font-medium tracking-tight text-white light:text-brand-main-50'

/** The surface every section's content sits on. */
export const SECTION_CARD_CLASS = 'es-raised rounded-lg'

/** Quiet secondary text: inline notes, empty states, loading lines. */
export const MUTED_TEXT_CLASS = 'text-white/40 light:text-brand-main-400'

/** The quiet icon button rows use for their menu, as on the Team page. */
export const ROW_MENU_TRIGGER =
  'grid size-8 place-items-center rounded-md text-brand-main-400 outline-none transition-colors hover:bg-black/[0.04] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[color:var(--es-row-menu-focus,color-mix(in_oklab,var(--color-brand-secondary-500)_50%,transparent))] data-[state=open]:bg-black/[0.04] dark:hover:bg-white/5'

export const ROW_DIVIDER = 'divide-y divide-brand-main-600/60'

/** One run of a sentence; strong runs are the names it is about. */
export interface Seg {
  text: string
  strong?: boolean
}

/** The square mark that leads a rule or role row. */
export function RuleIcon({ icon, className }: { icon: ReactNode; className?: string }) {
  return (
    <span className={cn('es-control grid size-8 shrink-0 place-items-center rounded-md text-brand-main-300', className)}>
      {typeof icon === 'string' ? <Icon icon={icon} className="size-4" /> : icon}
    </span>
  )
}

/** A rule written out, with the names it is about in the strong tier. */
export function Sentence({ segs, className }: { segs: Seg[]; className?: string }) {
  return (
    <span className={cn('text-brand-main-200', className)}>
      {segs.map((seg, i) =>
        seg.strong ? (
          <span key={i} className="font-medium text-brand-main-50">
            {seg.text}
          </span>
        ) : (
          <span key={i}>{seg.text}</span>
        ),
      )}
    </span>
  )
}

/**
 * The console's one place for explanatory copy: a small circled "i" beside
 * a title, label or value, with the explanation in a tooltip. Titles carry no
 * subtitle line under them; anything worth explaining goes here instead.
 *
 * It brings its own TooltipProvider (the app has none at the root) and opens
 * on hover, keyboard focus and tap.
 */
export function InfoTip({
  children,
  label,
  side = 'top',
  className,
}: {
  /** The explanation. Plain text gets the tooltip's own type styles. */
  children: string
  /** Accessible name for the button, e.g. "About sandbox compute". */
  label: string
  side?: 'top' | 'right' | 'bottom' | 'left'
  className?: string
}) {
  return (
    <TooltipProvider>
      <Tooltip side={side} content={children} openOnClick>
        <button
          type="button"
          aria-label={label}
          className={cn(
            'inline-flex shrink-0 items-center justify-center rounded-full align-middle text-white/40 transition-colors hover:text-white/80 focus-visible:text-white/80 focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-[color:var(--es-info-tip-focus,var(--color-brand-secondary-400))] light:text-brand-main-400 light:hover:text-brand-main-100 light:focus-visible:text-brand-main-100',
            className,
          )}
        >
          <Icon icon="lucide:info" className="size-3.5" aria-hidden />
        </button>
      </Tooltip>
    </TooltipProvider>
  )
}

/**
 * A section's title row: the title, its count and action. Titles carry no
 * line under them in this console; what needs explaining goes in the info
 * tip beside the title.
 */
export function SectionHead({
  title,
  count,
  action,
  info,
}: {
  title: string
  count?: number
  action?: ReactNode
  info?: string
}) {
  return (
    <div className="mb-3">
      <div className="flex min-h-8 items-center justify-between gap-3">
        <div className="inline-flex items-center gap-1.5">
          <h2 className={SECTION_TITLE_CLASS}>{title}</h2>
          {info && (
            <InfoTip label={`About ${title.toLowerCase()}`} className="translate-y-0.5">
              {info}
            </InfoTip>
          )}
          {count !== undefined && <span className={cn('ml-0.5 translate-y-0.5 font-mono text-xs', MUTED_TEXT_CLASS)}>{count}</span>}
        </div>
        {action}
      </div>
    </div>
  )
}

/** A failed load or a refused change, said where it happened. */
export function InlineError({
  message,
  onRetry,
  card = true,
  className,
}: {
  message: string
  onRetry?: () => void
  /** False inside something that is already a card. */
  card?: boolean
  className?: string
}) {
  return (
    <div role="alert" className={cn(card && cn(SECTION_CARD_CLASS, 'p-4'), 'space-y-3', className)}>
      <p className="text-sm text-danger">{message}</p>
      {onRetry && (
        <Button variant="outline" size="sm" onClick={onRetry}>
          Try again
        </Button>
      )}
    </div>
  )
}

/*
 * Loading placeholders. Only the data is a placeholder: headings, actions
 * and the section frame render for real, and each placeholder takes the
 * shape of the row it stands in for so nothing shifts when data arrives.
 * Tone-on-tone and still (no pulse, no shimmer): calm while waiting.
 */

/** A line of text that has not loaded yet. Height matches text-sm's x-height band. */
export function SkelLine({ className }: { className?: string }) {
  return <span aria-hidden="true" className={cn('block h-2.5 rounded-full bg-[var(--es-skel)]', className)} />
}

/** A solid shape: an avatar, a tile, a figure, a button. */
export function SkelBlock({ className }: { className?: string }) {
  return <span aria-hidden="true" className={cn('block rounded-md bg-[var(--es-skel)]', className)} />
}

// Varied so a column of rows does not read as a grid of identical bars.
const TITLE_W = ['w-36', 'w-48', 'w-28', 'w-40'] as const
const DETAIL_W = ['w-56', 'w-40', 'w-48', 'w-32'] as const

export interface SkelRowShape {
  /** The row's leading mark. */
  lead?: 'avatar' | 'tile' | 'card' | 'dot' | 'none'
  /** One line (a title) or two (a title and its detail). */
  lines?: 1 | 2
  /** A figure or meta text between the text and the end. */
  meta?: boolean
  /** The row's trailing control. */
  trail?: 'button' | 'icon' | 'text' | 'none'
}

function SkelRow({
  index,
  bare,
  lead = 'avatar',
  lines = 2,
  meta = false,
  trail = 'none',
}: SkelRowShape & { index: number; bare?: boolean }) {
  const i = index % TITLE_W.length
  return (
    <div className={cn('flex items-center gap-3', bare ? 'py-2 first:pt-0 last:pb-0' : 'px-4 py-3.5')}>
      {lead === 'avatar' && <SkelBlock className="size-8 shrink-0 rounded-full" />}
      {lead === 'tile' && <SkelBlock className="size-8 shrink-0 rounded-lg" />}
      {lead === 'card' && <SkelBlock className="h-7 w-10 shrink-0" />}
      {lead === 'dot' && <SkelBlock className="size-2 shrink-0 rounded-full" />}
      <div className="min-w-0 flex-1 space-y-2">
        <SkelLine className={cn('max-w-full', TITLE_W[i])} />
        {lines === 2 && <SkelLine className={cn('h-2 max-w-full opacity-70', DETAIL_W[i])} />}
      </div>
      {meta && <SkelLine className="hidden w-20 sm:block" />}
      {trail === 'button' && <SkelBlock className="h-8 w-16 shrink-0" />}
      {trail === 'icon' && <SkelBlock className="size-8 shrink-0" />}
      {trail === 'text' && <SkelLine className="w-14 shrink-0" />}
    </div>
  )
}

/**
 * A card of placeholder rows, divided like the loaded list. `label` is what
 * a screen reader hears ("Loading payment methods").
 */
export function SkelRows({
  count = 3,
  label,
  className,
  bare = false,
  flush = false,
  ...shape
}: SkelRowShape & {
  count?: number
  label: string
  className?: string
  /** Inside a section that is already a card: rows only, no card of their own. */
  bare?: boolean
  /** A full-width list with no card: the rows keep their padding. */
  flush?: boolean
}) {
  return (
    <div
      role="status"
      aria-label={label}
      className={cn(!bare && !flush && SECTION_CARD_CLASS, 'divide-y divide-brand-main-600/60', className)}
    >
      {Array.from({ length: count }, (_, i) => (
        <SkelRow key={i} index={i} bare={bare} {...shape} />
      ))}
    </div>
  )
}
