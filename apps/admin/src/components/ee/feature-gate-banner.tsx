import { useLimitPrompt } from '@/hooks/use-limit-prompt'
import { Button } from '@everstack/ui/components'
import { ArrowUpRight } from '@everstack/ui/icons'
import { RuleIcon } from '@everstack/ui/rows'

interface FeatureGateBannerProps {
    featureName: string
    description: string
    requiredTier: string
    upgradeUrl: string
    isCE?: boolean
}

/**
 * Full-page upgrade prompt for EE-gated features, said in the page's place
 * the way ListEmpty says an empty list: a lock mark, what the feature is,
 * the plan it needs, and one upgrade action. No card, no glow.
 */
export function FeatureGateBanner({
    featureName,
    description,
    requiredTier,
    upgradeUrl,
    isCE,
}: FeatureGateBannerProps) {
    const onUpgrade = useLimitPrompt(featureName)
    const isExternal = upgradeUrl.startsWith('http')

    return (
        <div className="grid h-full w-full content-center justify-items-center px-6 py-16 text-center">
            <RuleIcon icon="lucide:lock" className="mb-3 size-9 rounded-lg" />
            <p className="text-sm font-medium text-brand-main-50">{featureName}</p>
            <p className="mt-1 max-w-lg text-balance text-sm text-brand-main-200">{description}</p>
            <p className="mt-2 text-xs text-brand-main-400">
                {isCE ? (
                    <>
                        Available on Everstack Cloud, on the <span className="capitalize">{requiredTier}</span> plan
                        and up.
                    </>
                ) : (
                    <>
                        Needs the <span className="capitalize">{requiredTier}</span> plan or higher.
                    </>
                )}
            </p>
            <Button asChild className="mt-4 gap-1.5">
                <a
                    href={upgradeUrl}
                    onClick={onUpgrade}
                    {...(isExternal ? { target: '_blank', rel: 'noopener noreferrer' } : {})}
                >
                    Upgrade plan
                    <ArrowUpRight className="size-4" />
                </a>
            </Button>
        </div>
    )
}

interface FeatureGateInfoBannerProps {
    featureName: string
    message: string
    upgradeUrl: string
}

/**
 * Inline banner for tier-limited features (e.g. Pro tier with 24h limit).
 * Shows at the top of the page, not a full-page block.
 */
export function FeatureGateInfoBanner({ featureName, message, upgradeUrl }: FeatureGateInfoBannerProps) {
    const onUpgrade = useLimitPrompt(featureName)
    const isExternal = upgradeUrl.startsWith('http')

    return (
        <div className="flex items-center justify-between gap-4 border-b border-warning-border bg-warning-surface/60 px-4 py-2">
            <p className="text-xs text-warning">
                {message}
            </p>
            {isExternal ? (
                <a href={upgradeUrl} onClick={onUpgrade} target="_blank" rel="noopener noreferrer" className="shrink-0">
                    <Button variant="outline" size="sm" className="h-7 gap-1 text-xs border-warning-border text-warning hover:bg-warning-surface">
                        Upgrade
                        <ArrowUpRight className="size-3" />
                    </Button>
                </a>
            ) : (
                <a href={upgradeUrl} onClick={onUpgrade} className="shrink-0">
                    <Button variant="outline" size="sm" className="h-7 gap-1 text-xs border-warning-border text-warning hover:bg-warning-surface">
                        Upgrade
                        <ArrowUpRight className="size-3" />
                    </Button>
                </a>
            )}
        </div>
    )
}
