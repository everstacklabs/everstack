import { createFileRoute } from '@tanstack/react-router'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
import { ComingSoonRoute } from '@/components/common/coming-soon-route'

export const Route = createFileRoute('/evaluations/prompts-library')({
    component: EvaluationsPromptsLibraryPage,
})

function EvaluationsPromptsLibraryPage() {
    const gate = useFeatureGate(FeatureKey.PROMPT_MANAGEMENT)

    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Prompt Management"
                description="Version and manage prompt templates for consistent evaluation workflows."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }

    return (
        <ComingSoonRoute
            title="Prompts Library"
            description="Organize and version reusable prompts to support consistent evaluation and experimentation workflows."
        />
    )
}
