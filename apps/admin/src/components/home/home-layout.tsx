/**
 * The pieces the home page and the empty chat share, so the two stay one
 * design: the greeting, the composer frame, and the quiet chip its pickers
 * use. Colours come from the console tokens (brand-main flips in light), not
 * white/black alpha.
 */
import type { ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowUp, Loader2 } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { SkelLine } from '@everstack/ui/rows'

/** The page column: centred when it fits, scrolling from the top when not. */
export function HomeColumn({ children }: { children: ReactNode }) {
  return (
    <div className="flex h-full flex-col overflow-y-auto scrollbar-macos">
      <div className="m-auto flex w-full max-w-2xl flex-col gap-8 px-6 py-12">
        {children}
      </div>
    </div>
  )
}

export function HomeHero({
  title,
  subtitle,
}: {
  title: string
  subtitle: string
}) {
  return (
    <header className="space-y-1.5 text-center">
      <h1 className="text-2xl font-semibold tracking-tight text-brand-main-50">
        {title}
      </h1>
      <p className="text-sm text-brand-main-400">{subtitle}</p>
    </header>
  )
}

export const COMPOSER_FRAME =
  // Outline, not ring: a ring is a box-shadow and would replace es-floating's.
  'es-floating w-full rounded-xl focus-within:outline-2 focus-within:outline-offset-0 focus-within:outline-brand-secondary-500/40'

/** A picker inside the composer (model, agent): text until hovered. */
export const COMPOSER_CHIP =
  'flex h-7 items-center gap-1.5 rounded-md px-2 text-xs font-medium text-brand-main-300 transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 disabled:cursor-not-allowed disabled:opacity-50'

/** A titled card on the home page; its rows are HOME_ROW. */
export function HomeSection({
  title,
  action,
  children,
}: {
  title: string
  action?: { label: string; to: string }
  children: ReactNode
}) {
  return (
    <section aria-label={title} className="flex min-w-0 flex-col">
      <div className="mb-2 flex h-6 items-center justify-between gap-3 px-1">
        <h2 className="text-sm font-medium text-brand-main-50">{title}</h2>
        {action && (
          <Link
            to={action.to}
            className="text-xs text-brand-main-400 transition-colors hover:text-brand-main-50"
          >
            {action.label}
          </Link>
        )}
      </div>
      <div className="es-raised flex flex-1 flex-col rounded-lg p-1">{children}</div>
    </section>
  )
}

export const HOME_ROW =
  'group flex h-9 w-full min-w-0 items-center gap-2.5 rounded-md px-2.5 text-left text-sm outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-brand-secondary-500/50'

// Varied so a card of rows does not read as identical bars.
const SKEL_W = ['w-2/3', 'w-1/2', 'w-3/5', 'w-2/5'] as const

/** A card's placeholder rows while it loads: still, tone-on-tone, row height. */
export function HomeRowsLoading({ rows = 4 }: { rows?: number }) {
  return (
    <div role="status" aria-label="Loading">
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex h-9 items-center px-2.5">
          <SkelLine className={SKEL_W[i % SKEL_W.length]} />
        </div>
      ))}
    </div>
  )
}

/** A card with nothing in it: one quiet line, the height of a row. */
export function HomeEmpty({ children }: { children: ReactNode }) {
  return (
    <p className="flex min-h-9 items-center px-2.5 text-xs text-brand-main-400">
      {children}
    </p>
  )
}

/**
 * The composer's send button: primary once there is something to send.
 * `busy` covers both sending and the assistant still resolving.
 */
export function SendButton({
  ready,
  busy,
  disabled,
  onClick,
}: {
  ready: boolean
  busy: boolean
  disabled: boolean
  onClick: () => void
}) {
  return (
    <Button
      variant={ready ? 'default' : 'ghost'}
      size="icon"
      onClick={onClick}
      disabled={disabled}
      aria-label="Send"
      aria-busy={busy || undefined}
      className="size-7 rounded-lg"
    >
      {busy ? (
        <Loader2 className="size-4 animate-spin" />
      ) : (
        <ArrowUp className="size-4" />
      )}
    </Button>
  )
}
