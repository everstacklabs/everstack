import { createFileRoute } from '@tanstack/react-router'
import { PlaygroundDocument } from '@/components/playground/workspace'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { FeatureGateBanner } from '@/components/ee/feature-gate-banner'
export const Route = createFileRoute('/evaluations/playgrounds')({
    component: PlaygroundsPage,
})

function PlaygroundsPage() {
    const gate = useFeatureGate(FeatureKey.EVALUATIONS)
    if (gate.isBlocked) {
        return (
            <FeatureGateBanner
                featureName="Playgrounds"
                description="Chat with models, compare responses and evaluate prompts on test cases."
                requiredTier="Pro"
                upgradeUrl={gate.upgradeUrl}
                isCE={gate.isCE}
            />
        )
    }
    return <PlaygroundDocument search={{}} />
}
