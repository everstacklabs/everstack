import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { DraftStart } from '@/components/deployments/sandbox/draft-start'

// A sandbox that does not exist yet, described entirely by the address bar.
// Bad or missing values are not errors: the page falls back to a sandbox that
// can be created (see draftFrom in command-line.ts).
const draftSearchSchema = z.object({
    template: z.string().optional().catch(undefined),
    cpu: z.coerce.number().positive().optional().catch(undefined),
    memory: z.coerce.number().int().positive().optional().catch(undefined),
    network: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/sandboxes/start')({
    component: StartPage,
    validateSearch: draftSearchSchema,
})

function StartPage() {
    const search = Route.useSearch()
    return (
        <div className="flex h-full w-full flex-col">
            <DraftStart search={search} />
        </div>
    )
}
