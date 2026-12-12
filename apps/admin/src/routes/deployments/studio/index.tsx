import { ListError } from '@/components/layout/shell/list-error'
import { useMemo } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { SkelRows } from '@everstack/ui/rows'
import { useWorkflows } from '@/hooks/deployments/use-workflows'
import { WorkflowsTable } from '@/components/deployments/studio/list/workflows-table'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { usePermissions } from '@/hooks/auth/use-permissions'

const { Button } = ui

// The list is the page. Search lives in the URL, so a filtered list can be
// linked and survives Back; search and New workflow sit in the tab row.
const studioSearchSchema = z.object({
    q: z.string().optional().catch(undefined),
})

export const Route = createFileRoute('/deployments/studio/')({
    component: StudioListPage,
    validateSearch: studioSearchSchema,
})

function StudioListPage() {
    const { q = '' } = Route.useSearch()
    const navigate = Route.useNavigate()
    const { can } = usePermissions()
    const { data: workflows = [], isLoading, error, refetch } = useWorkflows()
    const create = can('resource:create') ? () => void navigate({ to: '/deployments/studio/new' }) : undefined
    const setQuery = (value: string) => void navigate({ search: (prev) => ({ ...prev, q: value || undefined }), replace: true })

    const rows = useMemo(() => {
        const term = q.trim().toLowerCase()
        if (!term) return workflows
        return workflows.filter(
            (w) => w.name.toLowerCase().includes(term) || (w.description ?? '').toLowerCase().includes(term),
        )
    }, [workflows, q])

    return (
        <div className="flex h-full w-full flex-col">
            <PageTabsTrailing>
                {(workflows.length > 0 || q) && (
                    <ToolbarSearch value={q} onChange={setQuery} placeholder="Search workflows" label="Search workflows" className="max-md:w-28" />
                )}
                {create && <PrimaryAction compact label="New workflow" className="h-7" onClick={create} />}
            </PageTabsTrailing>

            <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
                {isLoading ? (
                    <SkelRows count={5} label="Loading workflows" lead="dot" lines={1} meta trail="icon" flush className="es-rule-b" />
                ) : error ? (
                    <ListError title="Couldn't load workflows" error={error} onRetry={refetch} />
                ) : workflows.length === 0 ? (
                    <ListEmpty
                        icon="lucide:workflow"
                        title="No workflows yet"
                        action={create && <Button onClick={create}>New workflow</Button>}
                    >
                        A workflow chains agents, models and tools into steps. Test it here, then run it from an agent or a trigger.
                    </ListEmpty>
                ) : rows.length === 0 ? (
                    <ListEmpty
                        icon="lucide:search-x"
                        title="No workflows match"
                        action={
                            <Button variant="outline" onClick={() => setQuery('')}>
                                Show all workflows
                            </Button>
                        }
                    >
                        Nothing here has those words in its name or description.
                    </ListEmpty>
                ) : (
                    <WorkflowsTable workflows={rows} />
                )}
            </div>
        </div>
    )
}
