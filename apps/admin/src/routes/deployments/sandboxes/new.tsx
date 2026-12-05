import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { CreateSandboxPage } from '@/components/deployments/sandbox/create-sandbox-page'
import { EmptyStart } from '@/components/deployments/sandbox/empty-start'

const newSandboxSearchSchema = z.object({
    // When set, the create page pre-fills its form from this existing
    // sandbox so users can edit & recreate. Used by the "Edit configuration"
    // entry on orphan (non-agent-owned) sandboxes. Sandboxes have no
    // in-place update RPC, so editing means recreating.
    from: z.string().optional(),
    // The full form: custom image, git repository, environment variables and
    // host rules. Without it, New sandbox opens the same start line as the
    // empty list, which creates nothing until Start.
    // The app's parseSearch hands every value over as a string, so "true"
    // from the address bar has to count as well as a boolean from a Link.
    advanced: z
        .union([z.boolean(), z.enum(['true', 'false'])])
        .optional()
        .transform((value) => value === true || value === 'true'),
})

export const Route = createFileRoute('/deployments/sandboxes/new')({
    component: NewSandboxRoute,
    validateSearch: newSandboxSearchSchema,
})

function NewSandboxRoute() {
    const { from, advanced } = Route.useSearch()
    if (from || advanced) return <CreateSandboxPage recreateFromSandboxId={from} />
    return (
        <div className="flex h-full w-full flex-col">
            <EmptyStart />
        </div>
    )
}
