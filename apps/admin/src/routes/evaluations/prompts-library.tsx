import { createFileRoute } from '@tanstack/react-router'
import { ComingSoonRoute } from '@/components/common/coming-soon-route'

export const Route = createFileRoute('/evaluations/prompts-library')({
    component: EvaluationsPromptsLibraryPage,
})

function EvaluationsPromptsLibraryPage() {
    return (
        <ComingSoonRoute
            title="Prompts Library"
            description="Organize and version reusable prompts to support consistent evaluation and experimentation workflows."
        />
    )
}
