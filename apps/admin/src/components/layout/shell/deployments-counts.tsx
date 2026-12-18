import { cn } from '@/lib/utils'
import type { DeploymentsNavCounts } from '@/server/hosting-deployments'
import { deploymentsCountKey } from './products'

export type PageCount = { n: number; needsYou: boolean }

/**
 * A Deployments page's count: how many need you when any do, else how many
 * there are. Live shows only the Needs you total. A kind the caller cannot
 * read has no entry, so it shows nothing rather than a zero.
 */
export function deploymentsPageCount(href: string, counts?: DeploymentsNavCounts): PageCount | undefined {
  if (!counts) return undefined
  if (href === '/deployments') return counts.needs_you ? { n: counts.needs_you, needsYou: true } : undefined
  const key = deploymentsCountKey[href]
  const item = key ? counts.items[key] : undefined
  if (!item) return undefined
  if (item.needs_you) return { n: item.needs_you, needsYou: true }
  return item.count ? { n: item.count, needsYou: false } : undefined
}

export function NavCount({ count, className }: { count?: PageCount; className?: string }) {
  if (!count) return null
  return count.needsYou ? (
    <span
      title={`${count.n} need you`}
      className={cn('es-tone-bad shrink-0 rounded-full bg-(--tone-soft) px-1.5 text-center text-xs leading-[18px] font-medium text-(--tone) tabular-nums', className)}
    >
      {count.n}
      {/* Colour alone tells "need you" from a plain count; say it to a screen reader too. */}
      <span className="sr-only"> need you</span>
    </span>
  ) : (
    <span className={cn('min-w-4.5 shrink-0 text-right text-xs text-brand-main-400 tabular-nums', className)}>{count.n}</span>
  )
}
