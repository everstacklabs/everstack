/**
 * Small pieces the Functions page repeats: the signature, run ticks, a
 * labelled bench row, a segmented choice and a masked payload block.
 */
import type { ReactNode } from 'react'
import { cn } from '@/lib/utils'
import { replayMask } from '@/lib/replay-privacy'
import type { Function } from '@/server/functions'
import { signatureParams, type Tick } from './function-model'

/** `lookup_customer(email, include_orders?)`, the way the model sees it. */
export function Signature({ fn, muted, className }: { fn: Pick<Function, 'name' | 'parameters'>; muted?: boolean; className?: string }) {
  const params = signatureParams(fn.parameters)
  return (
    <span className={cn('min-w-0 truncate font-mono text-sm leading-5', className)} {...replayMask}>
      <span className={muted ? 'text-brand-main-400' : 'text-brand-main-50'}>{fn.name}</span>
      <span className="text-brand-main-400">
        ({params.map((p, i) => `${i ? ', ' : ''}${p.name}${p.optional ? '?' : ''}`).join('')})
      </span>
    </span>
  )
}

/** One tick per run, oldest left; failed runs carry the only colour. */
export function RunTicks({ ticks, className }: { ticks: Tick[]; className?: string }) {
  return (
    <span aria-hidden="true" className={cn('flex h-4 shrink-0 items-end gap-[2px]', className)}>
      {ticks.map((t, i) => (
        <span
          key={i}
          className={cn(
            'w-[3px] rounded-[1px]',
            t === 'none' && 'h-[3px] bg-[var(--es-skel)]',
            t === 'ok' && 'h-4 bg-brand-main-400',
            t === 'bad' && 'h-4 bg-[var(--es-bad)]',
          )}
        />
      ))}
    </span>
  )
}

/** A label on the left, its content on the right; on a phone the label and its action share a line above the content. */
export function BenchRow({ label, action, children, className }: { label: string; action?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <div
      className={cn(
        'grid grid-cols-[minmax(0,1fr)_auto] gap-x-6 gap-y-1.5 border-t border-[var(--es-edge)] py-3 first:border-t-0 @min-[42rem]/function-form:grid-cols-[8.5rem_minmax(0,1fr)_auto]',
        className,
      )}
    >
      <div className="col-start-1 row-start-1 pt-px text-xs text-brand-main-400">{label}</div>
      <div className="@container/field col-span-2 min-w-0 text-[13px] text-brand-main-100 @min-[42rem]/function-form:col-span-1 @min-[42rem]/function-form:col-start-2 @min-[42rem]/function-form:row-start-1">{children}</div>
      {action && <div className="col-start-2 row-start-1 @min-[42rem]/function-form:col-start-3">{action}</div>}
    </div>
  )
}

/** A quiet text link used for Edit, Copy and the like. */
export const BENCH_LINK =
  'rounded text-xs text-brand-main-300 outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] disabled:pointer-events-none disabled:opacity-50'

export { Segmented } from '@everstack/ui/rows'

/** Run input, output or an error: customer data, masked from session replay. */
export function Payload({ children, className, tone }: { children: ReactNode; className?: string; tone?: 'bad' }) {
  return (
    <pre
      {...replayMask}
      className={cn(
        'max-h-72 overflow-auto whitespace-pre-wrap break-words rounded-md border border-[var(--es-edge)] bg-brand-main-950 px-3 py-2.5 font-mono text-[13px] leading-5 text-brand-main-100',
        tone === 'bad' && 'text-[var(--es-bad)]',
        className,
      )}
    >
      {children}
    </pre>
  )
}

/** Pretty JSON when the text is JSON, the text as it is otherwise. */
export function formatResult(value: unknown): { text: string; language?: 'json' } {
  if (typeof value === 'string') {
    try {
      return { text: JSON.stringify(JSON.parse(value), null, 2), language: 'json' }
    } catch {
      return { text: value }
    }
  }
  return { text: JSON.stringify(value, null, 2) ?? 'null', language: 'json' }
}
