import { queryOptions, useQueries, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { useMyAccess } from '@/hooks/auth/use-my-access'
import { getActiveOrgId } from '@/lib/active-org'
import { getApiBaseUrl } from '@/lib/api-url'
import { hostingQuoteLabels, quoteHosting, type HostingPriceBook, type HostingQuoteItem } from '@/lib/hosting-quote'
import { useHostingRedesign } from '@/lib/hosting-redesign'
import type { DatabaseKind } from '@/server/app-services'
import { readHostingPrices, utcMonth } from '@/server/hosting-prices'
import { useProjectCapabilities } from './use-projects'

export { quoteHosting, type HostingPriceBook, type HostingQuoteItem }

// Gateways can reload a published revision a minute apart. A brief error,
// remount or stale replica must not take a visitor back to an older quote.
// Keep only the publication identity, never any of the caller's terms.
type Pin = Pick<HostingPriceBook, 'version' | 'sha256'>
const observed = new WeakMap<QueryClient, { month: string; pins: Map<string, Pin> }>()

function currentRevision(client: QueryClient, scope: string, book: HostingPriceBook | null) {
  if (!book || book.month !== utcMonth()) return null
  let history = observed.get(client)
  if (!history || history.month !== book.month) {
    history = { month: book.month, pins: new Map() }
    observed.set(client, history)
  }
  const previous = history.pins.get(scope)
  const { version, sha256 } = book
  if (previous && (version < previous.version || (version === previous.version && sha256 !== previous.sha256))) return null
  history.pins.set(scope, { version, sha256 })
  return book
}

// Observe the decision the Hosting shell already refreshes. A failed
// capability refresh can leave the old data in the cache, but revokes money.
export function useHostingPrices(): HostingPriceBook | null {
  const client = useQueryClient()
  const key = useHostingKey()
  const [base, org, user] = key
  const redesign = useHostingRedesign()
  const access = useMyAccess()
  const caps = useProjectCapabilities(false)
  const allowed = redesign && !!user && base === getApiBaseUrl() && org === getActiveOrgId()
    && access.isSuccess && !access.data.unavailable
    && (!access.data.enforced || access.data.permissions.includes('sandboxes.read'))
    && caps.isSuccess && caps.data.redesign === true && caps.data.enabled === true
    && caps.data.feature?.('show_prices') === true
  const now = new Date()
  const month = utcMonth(now)
  const nextMonth = Date.UTC(now.getUTCFullYear(), now.getUTCMonth() + 1, 1)
  // Remove the observer on revocation so TanStack aborts an in-flight
  // request. Merely disabling a query would let it finish and cache data.
  const queries = allowed ? [queryOptions({
    queryKey: ['hosting-prices', ...key, month],
    queryFn: async ({ signal }) => {
      const book = await readHostingPrices(signal, base, org, month)
      signal.throwIfAborted()
      return currentRevision(client, JSON.stringify(key), book)
    },
    retry: false,
    gcTime: 0,
    refetchOnMount: 'always',
    refetchOnWindowFocus: 'always',
    refetchInterval: 60_000,
    staleTime: ({ state }) => Math.min(75_000, nextMonth - state.dataUpdatedAt),
  })] : []
  const [prices] = useQueries({ queries })
  return allowed && prices?.isSuccess && prices.isFetchedAfterMount && !prices.isStale && prices.data?.month === month
    ? prices.data : null
}

// Use the catalog or the gateway's saved machine settings, never the size
// name. The quote resolves exact shapes before trying the metered formula.
export function machineItem(itemKey: string, machineClass: unknown, size?: { cpu?: number; memoryMb?: number },
  count = 1): HostingQuoteItem {
  return {
    item_key: itemKey, rate_key: 'compute.formula', count,
    ...(typeof machineClass === 'string' && size?.cpu && size.memoryMb ? {
      verified_shape: { class: machineClass, cpu_millis: size.cpu * 1000, memory_mib: size.memoryMb },
    } : {}),
  }
}

// The single-size app-services API provisions these two legacy templates.
// Never infer a new catalog tier from allocated storage.
const legacyRates = {
  postgres: 'database.postgres.legacy-1c-512m-1gib',
  redis: 'database.redis.legacy-256mb',
} as const

export function legacyDatabaseItem(itemKey: string, kind: DatabaseKind, storageGiB?: number, existing = false): HostingQuoteItem {
  return { item_key: itemKey, rate_key: storageGiB === 1 ? legacyRates[kind] : '', count: 1, existing }
}

// Keep micros exact through formatting, even beyond Number.MAX_SAFE_INTEGER.
function dollars(micros: string, hourly = false) {
  const amount = BigInt(micros)
  if (!hourly && amount > 0n && amount < 5_000n) return '<$0.01'
  const units = hourly ? amount : (amount + 5_000n) / 10_000n
  const scale = hourly ? 1_000_000n : 100n
  const decimal = (units % scale).toString().padStart(hourly ? 6 : 2, '0').replace(/0+$/, '').padEnd(2, '0')
  return '$' + (units / scale).toLocaleString('en-US') + '.' + decimal
}

const monthName = new Intl.DateTimeFormat('en-US', { month: 'long', timeZone: 'UTC' })

// A bucket varies with use. Project its current size over one whole month,
// using the same decimal GB as pricing.Book.Value. No inferred transfers.
export function BucketEstimate({ book, bytes, rateOnly = false }: {
  book: HostingPriceBook | null; bytes?: number; rateOnly?: boolean
}) {
  if (!book) return null
  const key = 'storage.bucket'
  const line = quoteHosting(book, [{ item_key: key, rate_key: key, count: 1 }])?.lines[0]
  const rate = book.byKey.get(key)
  if (line?.reason !== 'varies_with_use' || rate?.unit !== 'gb_month' || rate.unit_micros === null) {
    return <span className="start-meta">Estimate unavailable</span>
  }
  const gb = 1_000_000_000n
  const units = bytes !== undefined && Number.isSafeInteger(bytes) && bytes >= 0 ? BigInt(bytes) * BigInt(rate.unit_micros) : null
  const estimate = units === null ? 'Estimate unavailable' : (units > 0n && units < gb ? '<$0.01' :
    dollars(((units + gb / 2n) / gb).toString())) + ' a month at this size'
  return <span className="start-meta tabular-nums wrap-anywhere">
    Tentative · {dollars(rate.unit_micros, true)}/GB-month{!rateOnly && <> · {estimate}
      {book.allowances.some((entry) => entry.metric === key) && ' before plan allowances'}</>}
  </span>
}

export function HostingEstimate({ book, items, variant = 'detail', title }: {
  book: HostingPriceBook | null
  items: readonly HostingQuoteItem[]
  variant?: 'detail' | 'compact' | 'choice'
  title?: string
}) {
  if (!book || !items.length) return null
  const quote = quoteHosting(book, items)
  if (!quote) return null
  if (!quote.lines.length) return <span className="text-xs text-brand-main-300">Already provisioned</span>

  const { lines, sandbox_today_full_month_micros: sandbox, tentative_full_month_micros: tentative } = quote
  const single = lines.length === 1 ? lines[0] : undefined
  const rate = single && book.byKey.get(single.rate_key)
  const hourly = single && rate?.sandbox_today && sandbox !== undefined
    ? dollars((BigInt(rate.sandbox_today.hour_micros) * BigInt(single.count)).toString(), true) : undefined
  const compact = variant !== 'detail'
  const machine = sandbox !== undefined || lines.some((line) => line.sandbox_reason)
  const month = monthName.format(new Date(book.month + '-01T00:00:00Z'))
  const pending = lines.some((line) => line.reason === 'price_pending')
    ? hostingQuoteLabels.price_pending : hostingQuoteLabels.varies_with_use
  const row = variant === 'choice' ? 'grid text-right' : 'flex flex-wrap items-baseline gap-x-1.5'
  return (
    <span className="grid min-w-0 gap-0.5 text-xs leading-[18px] text-brand-main-300 tabular-nums wrap-anywhere">
      {title && <span className="font-medium text-brand-main-100">{title}</span>}
      {machine && <span className={row}>
        <span className="text-pretty">{compact ? 'Sandbox today' : hostingQuoteLabels.sandbox}</span>
        <span className="font-medium text-brand-main-100">
          {sandbox === undefined ? hostingQuoteLabels.unavailable : <>
            {hourly && hourly + ' an hour'}
            {(!compact || !hourly) && <>{hourly && ' · '}{dollars(sandbox)} if run all {month}</>}
          </>}
        </span>
      </span>}
      <span className={row}>
        <span>{compact ? 'Tentative Hosting' : hostingQuoteLabels.tentative}</span>
        <span className="font-medium text-brand-main-100">
          {tentative === undefined ? pending : dollars(tentative) + ' a month'}
        </span>
        {tentative !== undefined && rate?.label && <span>{rate.label}</span>}
      </span>
    </span>
  )
}
