import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { MemoryIndex } from '@/components/deployments/memory/memory-index'

const memorySearchSchema = z.object({
    search: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/memory/')({
    component: MemoryIndexPage,
    validateSearch: memorySearchSchema,
})

function MemoryIndexPage() {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    return (
        <MemoryIndex
            search={search.search ?? ''}
            onSearch={(q) => navigate({ search: { search: q || undefined }, replace: true })}
        />
    )
}
