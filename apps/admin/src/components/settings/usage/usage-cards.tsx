import type { ReactNode } from 'react'
import { Gauge } from 'lucide-react'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { SettingsCard, SettingsNote, SettingsRow } from '@/components/deployments/sandbox/settings-rows'
import { formatBytes, getLimitLabel } from '@/config/plans'
import type { NormalizedLicenseStatus } from '@/hooks/license/use-license-status'
import { MeterTrack, MetricBar } from './metric-bar'
import { usageAmount } from './usage-amount'

type Usage = NormalizedLicenseStatus['usage']
type Limit = NormalizedLicenseStatus['license']['usage_limits'][number]

function Figure({ children }: { children: ReactNode }) {
    return <span className="font-mono text-[13px] tabular-nums text-brand-main-50">{children}</span>
}

function sinceReset(usage: Usage) {
    if (!usage.last_reset) return undefined
    const date = new Date(usage.last_reset)
    if (!Number.isFinite(date.getTime())) return undefined
    return (
        'Since ' +
        date.toLocaleString('en-US', {
            month: 'short',
            day: 'numeric',
            hour: 'numeric',
            minute: '2-digit',
            timeZone: 'UTC',
            timeZoneName: 'short',
        })
    )
}

function cacheRate(usage: Usage) {
    const total = usage.cache_hits + usage.cache_misses
    return total > 0 ? (usage.cache_hits / total) * 100 : undefined
}

function Estimate({ usage, savings = false }: { usage: Usage; savings?: boolean }) {
    const missing = savings ? usage.unpriced_cached_calls : usage.unpriced_model_calls
    const amount = savings ? usage.cache_savings_usd : usage.estimated_cost_usd
    const kind = savings ? 'cached' : 'model'
    const detail =
        missing == null
            ? 'Price coverage unavailable'
            : missing > 0
              ? `Known subtotal · ${missing.toLocaleString()} ${kind} ${missing === 1 ? 'call' : 'calls'} excluded`
              : savings
                ? 'Estimated cost avoided on cache hits'
                : 'Cache hits already cost zero'
    return (
        <SettingsRow label={savings ? 'Cache savings' : 'Model estimate'} detail={detail}>
            <Figure>{amount === 0 && missing !== 0 ? 'Unavailable' : usageAmount(amount)}</Figure>
        </SettingsRow>
    )
}

function PlanLimit({ limit, usage, since }: { limit: Limit; usage: Usage; since?: string }) {
    const type = limit.type.toUpperCase()
    const measured: Record<string, [string, number, string | undefined]> = {
        RPM: ['Requests per minute', usage.requests_in_min, 'Current minute'],
        RPS: ['Requests per second', usage.requests_in_sec, 'Current second'],
        RPH: ['Requests per hour', usage.requests_in_hour, 'Current hour'],
        TOKENS: ['Total tokens', usage.total_tokens, since],
        REQUESTS: ['Total requests', usage.total_requests, since],
    }
    const metric = measured[type]
    if (since && metric) {
        return <MetricBar label={metric[0]} value={metric[1]} description={metric[2]} limit={limit.limit} />
    }
    const label = metric?.[0] ?? getLimitLabel(type)
    const cap =
        limit.limit === -1
            ? 'No limit'
            : type.endsWith('_BYTES')
              ? formatBytes(limit.limit, 2, 'iec')
              : type.endsWith('_MB')
                ? formatBytes(limit.limit * 1024 * 1024, 2, 'iec')
                : type.endsWith('_SECONDS')
                  ? `${limit.limit.toLocaleString()} s`
                  : limit.limit.toLocaleString()
    return (
        <SettingsRow label={label} detail="Not reported by this gateway">
            <Figure>{limit.limit === -1 ? cap : `Limit · ${cap}`}</Figure>
        </SettingsRow>
    )
}

export function GatewayUsageSummary({ usage }: { usage: Usage }) {
    const since = sinceReset(usage)
    const rate = cacheRate(usage)
    return (
        <SettingsCard
            id="current-usage"
            title="Current usage"
            info="Local gateway counters. Usage has the full breakdown."
            sub={since}
        >
            {since ? (
                <>
                    <SettingsRow label="Requests this minute">
                        <Figure>{usage.requests_in_min.toLocaleString()}</Figure>
                    </SettingsRow>
                    <SettingsRow label="Total requests">
                        <Figure>{usage.total_requests.toLocaleString()}</Figure>
                    </SettingsRow>
                    <SettingsRow label="Total tokens">
                        <Figure>{usage.total_tokens.toLocaleString()}</Figure>
                    </SettingsRow>
                    <SettingsRow label="Cache hit rate">
                        <Figure>{rate == null ? 'No requests yet' : `${rate.toFixed(1)}%`}</Figure>
                    </SettingsRow>
                    <Estimate usage={usage} />
                </>
            ) : (
                <SettingsNote>Usage unavailable on this gateway.</SettingsNote>
            )}
        </SettingsCard>
    )
}

export function GatewayUsageCards({ usage, limits, action }: { usage: Usage; limits: Limit[]; action?: ReactNode }) {
    const since = sinceReset(usage)
    const rate = cacheRate(usage)
    const unavailable = <SettingsNote>Usage unavailable on this gateway.</SettingsNote>
    return (
        <div className="grid gap-7 lg:grid-cols-2">
            <SettingsCard
                id="plan-limits"
                title="Plan limits"
                info="Local counters are shown only for usage measured by this gateway."
                action={action}
            >
                {limits.length ? (
                    limits.map((limit) => <PlanLimit key={limit.type} usage={usage} limit={limit} since={since} />)
                ) : (
                    <ListEmpty compact icon={Gauge} title="No limits reported">
                        This gateway has not reported any plan limits.
                    </ListEmpty>
                )}
            </SettingsCard>
            <SettingsCard
                id="tokens"
                title="Tokens"
                headline={since && `${usage.total_tokens.toLocaleString()} tokens`}
                sub={since}
            >
                {since ? (
                    <>
                        <SettingsRow label="Input tokens">
                            <Figure>{usage.total_input_tokens.toLocaleString()}</Figure>
                        </SettingsRow>
                        <SettingsRow label="Output tokens">
                            <Figure>{usage.total_output_tokens.toLocaleString()}</Figure>
                        </SettingsRow>
                    </>
                ) : (
                    unavailable
                )}
            </SettingsCard>
            <SettingsCard
                id="cost"
                title="Cost and savings"
                sub={since}
                info="Catalog estimates for measured model calls. Cache savings are shown separately. Your provider invoice may differ."
            >
                {since ? (
                    <>
                        <Estimate usage={usage} />
                        <Estimate usage={usage} savings />
                    </>
                ) : (
                    unavailable
                )}
            </SettingsCard>
            <SettingsCard
                id="cache"
                title="Cache"
                info="A request counts as a hit only when all its model calls came from cache."
                headline={since && (rate == null ? 'No requests yet' : `${rate.toFixed(1)}% hit rate`)}
                sub={since && rate != null && <MeterTrack percentage={rate} neutral className="mt-2" />}
            >
                {since ? (
                    <>
                        <SettingsRow label="Cache hits">
                            <Figure>{usage.cache_hits.toLocaleString()}</Figure>
                        </SettingsRow>
                        <SettingsRow label="Cache misses">
                            <Figure>{usage.cache_misses.toLocaleString()}</Figure>
                        </SettingsRow>
                    </>
                ) : (
                    unavailable
                )}
            </SettingsCard>
        </div>
    )
}
