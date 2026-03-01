import { createFileRoute } from '@tanstack/react-router'
import { ComingSoonRoute } from '@/components/common/coming-soon-route'

export const Route = createFileRoute('/evaluations/playground')({
    component: EvaluationsPlaygroundPage,
})

function EvaluationsPlaygroundPage() {
    return (
        <ComingSoonRoute
            title="Playground"
            description="Run quick experiments against prompts and models before promoting them into datasets or evaluation runs."
        />
    )
}
