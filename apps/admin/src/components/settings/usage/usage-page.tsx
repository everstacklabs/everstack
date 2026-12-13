import { ListEmpty } from '@/components/layout/shell/list-empty'
import { replayMask } from '@/lib/replay-privacy'
import type { ReactNode } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useLicenseStatus, useRefreshLicense, useLicenseInfo } from '@/hooks/license/use-license-status'
import { Icon } from '@iconify/react'
import { RefreshCw, ShieldCheck, Gauge } from 'lucide-react'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import { cn } from '@everstack/utils/functions/cn'
import { InlineError, SkelBlock, SkelLine } from '@everstack/ui/rows'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { CARD, SettingsCard, SettingsRow, friendlyTime } from '@/components/deployments/sandbox/settings-rows'
import { MeterTrack, MetricBar } from './metric-bar'
import { NoticeBand } from './notice-band'

dayjs.extend(relativeTime)

// License status and usage: a summary of the plan in force, then a card per
// area (plan limits, tokens, cost, cache). The page row carries when the
// numbers were last fetched, a refresh, and the way to the subscription.



const capitalize = (value: string) => value.charAt(0).toUpperCase() + value.slice(1)

export function UsagePage() {
    const navigate = useNavigate()
    const { data, isLoading, isError, error, dataUpdatedAt } = useLicenseStatus({
        enablePolling: true,
        pollingInterval: 30000,
    })
    const refreshMutation = useRefreshLicense()
    const { isLocked, isSpendBlocked, isExpiringSoon, isTrialExpiringSoon } = useLicenseInfo()

    const handleRefresh = () => {
        refreshMutation.mutate()
    }

    const updated = dataUpdatedAt ? friendlyTime(dataUpdatedAt) : undefined

    const toolbar = (
        <PageTabsTrailing>
            <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                {updated && <span className="text-xs text-brand-main-400 max-md:hidden">Updated {updated}</span>}
                <QuietIconButton
                    label="Refresh license status"
                    icon={
                        <RefreshCw
                            aria-hidden
                            className={cn('size-3.5', refreshMutation.isPending && 'animate-spin')}
                        />
                    }
                    onClick={handleRefresh}
                    disabled={refreshMutation.isPending}
                />
                <PrimaryAction compact
                    label="Manage subscription"
                    className="h-7"
                    icon={<Icon icon="stash:billing-info-duotone" aria-hidden />}
                    onClick={() =>
                        void navigate({ to: '/settings/billing', search: { upgrade_success: false, plan: undefined } })
                    }
                />
            </div>
        </PageTabsTrailing>
    )

    if (isLoading) {
        return (
            <div className="min-h-0 flex-1 overflow-auto">
                {toolbar}
                <div className="space-y-7 p-4 pb-10" role="status" aria-busy="true" aria-label="Loading license information">
                    <div className={`${CARD} flex items-center gap-4 p-4`}>
                        <SkelBlock className="size-10 rounded-lg" />
                        <div className="flex-1 space-y-2">
                            <SkelLine className="w-32" />
                            <SkelLine className="w-56" />
                        </div>
                    </div>
                    <div className="grid gap-7 lg:grid-cols-2">
                        {['Plan limits', 'Tokens', 'Cost and savings', 'Cache'].map((title) => (
                            <SettingsCard key={title} id={title.toLowerCase().replace(/\s+/g, '-')} title={title}>
                                {[0, 1, 2].map((i) => (
                                    <SettingsRow key={i} label={<SkelLine className="w-28" />}>
                                        <SkelLine className="w-16" />
                                    </SettingsRow>
                                ))}
                            </SettingsCard>
                        ))}
                    </div>
                </div>
            </div>
        )
    }

    if (isError) {
        return (
            <div className="min-h-0 flex-1 overflow-auto">
                {toolbar}
                <div className="p-4">
                    <InlineError
                        message={`Could not load license information. ${error?.message || ''}`.trim()}
                        onRetry={handleRefresh}
                    />
                </div>
            </div>
        )
    }

    if (!data) return null

    const { license, usage, gateway } = data
    const lookups = usage.cache_hits + usage.cache_misses
    const hitRate = lookups > 0 ? (usage.cache_hits / lookups) * 100 : 0
    const since = usage.last_reset && dayjs(usage.last_reset).isValid() ? `Since ${dayjs(usage.last_reset).format('MMM D')}` : 'Since the last reset'


}

function Figure({ children }: { children: ReactNode }) {
    return <span className="font-mono text-[13px] tabular-nums text-brand-main-50">{children}</span>
}
