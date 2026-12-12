import { ListError } from '@/components/layout/shell/list-error'
import type { FeatureKeyType } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { isFeatureGateError } from '@/lib/feature-gate-error'
import { FeatureGateBanner } from './feature-gate-banner'

interface FeatureGatedErrorProps {
    /** The query error to render. */
    error: unknown
    onRetry: () => unknown
    /** Feature this view is gated on, drives the upgrade URL / CE detection. */
    featureKey: FeatureKeyType
    /** Human-readable feature name (e.g. "Voice", "Alerts"). */
    featureName: string
    /** Upgrade-prompt blurb; falls back to a generic line. */
    description?: string
    /** Plan required for the feature. Most gated features are Pro+. */
    requiredTier?: string
}

/**
 * Renders a query error in a UI-friendly way:
 *   - a feature-gate denial (FailedPrecondition "requires a higher plan")
 *     becomes the upgrade banner instead of a raw red error string;
 *   - any other error stays in the list with a retry action.
 *
 * Use this in the `if (error)` branch of a gated page's data view. It exists
 * because the frontend feature gate and the backend gate can disagree (e.g.
 * stale `availableFeatures`), so a gated page can render and fire a query that
 * the backend then denies, this turns that denial into the right prompt.
 */
export function FeatureGatedError({
    error,
    onRetry,
    featureKey,
    featureName,
    description,
    requiredTier = 'Pro',
}: FeatureGatedErrorProps) {
    const gate = useFeatureGate(featureKey)

    if (isFeatureGateError(error)) {
        return (
            <FeatureGateBanner
                featureName={featureName}
                description={
                    description ??
                    `${featureName} isn't included in your current plan.`
                }
                requiredTier={requiredTier}
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return <ListError title={`Couldn't load ${featureName.toLowerCase()}`} error={error} onRetry={onRetry} />
}
