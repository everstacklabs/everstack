import { replayMask } from '@/lib/replay-privacy'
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
import { GatewayUsageCards } from './usage-cards'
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
    const ends = license.is_paid
        ? license.expires_at && `license expires ${dayjs(license.expires_at).format('MMM D, YYYY')}`
        : license.trial_expires && `free plan ends ${dayjs(license.trial_expires).format('MMM D, YYYY')}`

    return (
        <div className="min-h-0 flex-1 overflow-auto">
            {toolbar}

            {isLocked && (
                <NoticeBand tone="danger" icon="lucide:lock" title="Gateway locked">
                    {gateway.lock_reason}
                </NoticeBand>
            )}

            {isSpendBlocked && !isLocked && (
                <NoticeBand tone="warning" icon="lucide:triangle-alert" title="Usage limit reached">
                    {gateway.spend_blocked_reason || 'AI gateway requests are paused. Upgrade your plan or wait for limits to reset.'}
                </NoticeBand>
            )}

            {(isExpiringSoon || isTrialExpiringSoon) && !isLocked && !isSpendBlocked && (
                <NoticeBand tone="warning" icon="lucide:triangle-alert" title={license.is_paid ? 'License expiring soon' : 'Free plan ending soon'}>
                    {license.is_paid && license.expires_at
                        ? `Your license expires ${dayjs(license.expires_at).fromNow()}. Please renew to avoid service interruption.`
                        : license.trial_expires
                            ? `Your free plan ends ${dayjs(license.trial_expires).fromNow()}. Upgrade to continue using all features.`
                            : 'Please upgrade to avoid service interruption.'}
                </NoticeBand>
            )}

            <div className="space-y-7 p-4 pb-10">
                <section id="summary" aria-label="Summary" className={`${CARD} flex flex-wrap items-center gap-x-4 gap-y-2 p-4`}>
                    <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-[var(--es-control-bg)] text-brand-main-300">
                        <ShieldCheck className="size-4" aria-hidden="true" />
                    </span>
                    <div className="min-w-0 flex-1">
                        <p className="truncate text-[15px] font-medium text-brand-main-50">{capitalize(license.tier || 'Free')} plan</p>
                        <p className="mt-0.5 flex flex-wrap items-center gap-x-1.5 text-xs text-brand-main-400">
                            {!license.active && <span className="size-1.5 rounded-full bg-danger-solid" aria-hidden="true" />}
                            {[license.status ? capitalize(license.status) : license.active ? 'Active' : 'Inactive', ends].filter(Boolean).join(' · ')}
                        </p>
                    </div>
                </section>

                <GatewayUsageCards usage={usage} limits={license.usage_limits} />
            </div>
        </div>
    )
}
