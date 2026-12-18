import { createFileRoute } from '@tanstack/react-router'
import { editorSearch } from '@/components/evaluations/definition'
import { CreateEvalRunPage } from '@/components/evaluations/create-eval-run-page'
import { EvaluationsGate } from '@/components/evaluations/overview-controls'

export const Route = createFileRoute('/evaluations/runs_/new')({
    validateSearch: editorSearch,
    component: NewEvaluation,
})

function NewEvaluation() {
    const search = Route.useSearch()
    return <EvaluationsGate><CreateEvalRunPage once search={search} /></EvaluationsGate>
}
