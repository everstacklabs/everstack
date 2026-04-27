
// Type definitions for billing and plans


export interface PlanFeature {
}

export interface PlanUsageLimit {
}

export interface PerSeatPricing {
}

export interface Plan {
    pricing: {
    }
}

// API response type for billing plans endpoint
export interface PlansApiResponse {
}

// Formatted plan limits for display
export interface FormattedPlanLimits {
}

// Plan features with formatted limits
export interface PlanFeatures {
}


// Plan tier ranking for upgrade/downgrade detection
export const PLAN_RANK: Record<string, number> = {
    free: 0,
    basic: 1,
    pro: 2,
    enterprise: 3,
}

// Plan accent colors + default CTA labels. Mirror of the landing
// page's planMeta (apps/landing/src/lib/plans.ts) so the in-product
// Plans tab uses the same brand palette.
export const PLAN_META: Record<string, { accent: string; cta: string }> = {
}

// Seat-count copy. Mirrors the landing page's formatSeats so cards
// across pricing-preview and the in-product Plans tab read the same.
export function formatSeatsLabel(seatLimit: number): string {
}

// Helper function to get human-readable feature descriptions.
// Programmer names from plans.json get mapped to copy that's safe to
// show on a public pricing card. Anything not in the map falls
// through to a Title-Case fallback so an unknown flag still renders
// something readable rather than `persistent_troopers`.
export function getFeatureDescription(feature: PlanFeature): string {
    const descriptions: Record<string, string> = {
    }
}

// Human-readable labels and tooltips for usage limit types
const LIMIT_LABELS: Record<string, { label: string; tooltip: string }> = {
}

export function getLimitLabel(type: string): string {
}

export function getLimitTooltip(type: string): string {
}

// Helper to format plan limit values for display
function formatPlanLimitValue(value: number): string {
}

// Helper function to format usage limits
export function formatUsageLimit(limit: PlanUsageLimit): string {
    if (limit.value === -1) {
    }
}

// Get formatted limits from a plan's usage_limits array
export function getPlanLimits(plan: Plan | undefined): FormattedPlanLimits {

    const limits: FormattedPlanLimits = {
    }

    for (const limit of plan.usage_limits || []) {
    }

}

export function getPlanFeatures(
    tier: string,
): PlanFeatures {

    // Try to get from API data first
    if (plansConfig && plansConfig[normalizedTier]) {
        return {
            name: plan.name,
            limits: getPlanLimits(plan),
        }
    }

    return FALLBACK_PLAN_LIMITS[normalizedTier] || {
        name: tier.charAt(0).toUpperCase() + tier.slice(1),
    }
}

// Check if changing from current tier to target tier is a downgrade
export function isDowngrade(currentTier: string, targetTier: string): boolean {
}

// Check if changing from current tier to target tier is an upgrade
export function isUpgrade(currentTier: string, targetTier: string): boolean {
}

