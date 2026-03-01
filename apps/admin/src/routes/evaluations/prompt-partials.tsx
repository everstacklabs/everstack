import { createFileRoute } from '@tanstack/react-router'
import { ComingSoonRoute } from '@/components/common/coming-soon-route'

export const Route = createFileRoute('/evaluations/prompt-partials')({
    component: EvaluationsPromptPartialsPage,
})

function EvaluationsPromptPartialsPage() {
    return (
        <ComingSoonRoute
            title="Prompt Partials"
            description="Create and manage shared prompt fragments that can be composed into larger prompt templates."
        />
    )
}
