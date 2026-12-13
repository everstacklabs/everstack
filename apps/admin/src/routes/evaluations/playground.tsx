import { createFileRoute, Link } from '@tanstack/react-router'
import { Workbench } from '@/components/evaluations/workbench/workbench'
import { EvaluationsGate } from '@/components/evaluations/overview-controls'
import { z } from 'zod'
import { Button } from '@everstack/ui/components'
import { usePlayground } from '@/hooks/evaluations/use-playgrounds'
import { PlaygroundDocument } from '@/components/playground/workspace'

const playgroundSearchSchema = z.object({
  id: z.string().optional(),
  draft: z.string().min(1).optional().catch(undefined),
  against: z.string().optional(),
  candidate: z.string().optional(),
  measure: z.string().optional(),
  model: z.string().optional(),
  system: z.string().optional(),
  user: z.string().optional(),
  temperature: z.string().optional(),
  fromTrace: z.string().optional(),
  fromSpan: z.string().optional(),
})
export const Route = createFileRoute('/evaluations/playground')({
  component: PlaygroundPage,
  validateSearch: playgroundSearchSchema,
})

function PlaygroundPage() {
  return (
    <EvaluationsGate>
      <PlaygroundContent />
    </EvaluationsGate>
  )
}

function PlaygroundContent() {
  const search = Route.useSearch()
  const doc = usePlayground(search.id ?? '')
  if (search.draft || search.candidate) return <Workbench search={search} />
  if (search.id && doc.data?.id !== search.id) {
    return (
      <div className="grid h-full place-content-center gap-4 text-center text-sm text-brand-main-100">
        {doc.isPending ? (
          'Loading playground…'
        ) : (
          <>
            <p role="alert">Couldn’t open this playground.</p>
            <Button variant="outline" onClick={() => void doc.refetch()}>
              Retry
            </Button>
            <Link to="/evaluations/playgrounds">Back to playgrounds</Link>
          </>
        )}
      </div>
    )
  }
  return (
    <PlaygroundDocument
      search={search}
      key={search.id ?? JSON.stringify(search)}
      doc={search.id ? doc.data : undefined}
    />
  )
}
