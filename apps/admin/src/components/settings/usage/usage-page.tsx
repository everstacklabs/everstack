import { replayMask } from '@/lib/replay-privacy'
import type { ReactNode } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { useLicenseStatus, useRefreshLicense, useLicenseInfo } from '@/hooks/license/use-license-status'
import { Icon } from '@iconify/react'
import { RefreshCw, ShieldCheck } from 'lucide-react'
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


    if (isLoading) {
    }

    if (isError) {
        return (
            <div className="min-h-0 flex-1 overflow-auto">
                {toolbar}
                <div className="p-4 md:p-6">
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
    const since = `Since ${dayjs(usage.last_reset).format('MMM D')}`


}

function Figure({ children }: { children: ReactNode }) {
    return <span className="font-mono text-[13px] tabular-nums text-brand-main-50">{children}</span>
}
