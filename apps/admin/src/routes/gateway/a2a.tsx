import { replayMask } from '@/lib/replay-privacy'
import { useRef } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { A2aPublishTable } from '@/components/gateway/a2a/a2a-publish-table'
import { RemoteAgents, type RemoteAgentsHandle } from '@/components/gateway/a2a/remote-agents'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews } from '@/components/layout/shell/page-views'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useRemoteAgents } from '@/hooks/gateway/use-interop'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'

const A2A_TABS = ['publish', 'remotes'] as const
type A2aTab = (typeof A2A_TABS)[number]

const a2aSearchSchema = z.object({
    tab: z.enum(A2A_TABS).optional().catch(undefined),
})

const MEMORY_KEYS = ['tab'] as const

export const Route = createFileRoute('/gateway/a2a')({
    component: A2aPage,
    validateSearch: a2aSearchSchema,
    beforeLoad: restorePageMemory('a2a', MEMORY_KEYS, (s) => a2aSearchSchema.safeParse(s).success),
})

function A2aPage() {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    const agents = useAgents()
    const remotes = useRemoteAgents()
    const remotesRef = useRef<RemoteAgentsHandle>(null)
    useRememberPage('a2a', { tab: search.tab }, MEMORY_KEYS)

    // With no view chosen, open where there is something: a tenant with no
    // agents of its own but saved connections lands on those.
    const tab: A2aTab =
        search.tab ??
        (agents.isSuccess && (agents.data?.length ?? 0) === 0 && (remotes.data?.length ?? 0) > 0 ? 'remotes' : 'publish')
    return (
        <div className="flex h-full w-full flex-col">
            <PageToolbar>
                <PageViews<A2aTab>
                    label="A2A views"
                    value={tab}
                    onChange={(value) => navigate({ search: { tab: value }, replace: true })}
                    tabs={[
                        { key: 'publish', label: 'Your agents', count: agents.data?.length },
                        { key: 'remotes', label: 'Remote agents', count: remotes.data?.length },
                    ]}
                />
            </PageToolbar>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                    {tab === 'remotes' && (
                        <PrimaryAction compact label="Add remote agent" className="h-7" onClick={() => remotesRef.current?.add()} />
                    )}
                </div>
            </PageTabsTrailing>
            <div className="min-h-0 flex-1 overflow-auto">
                {tab === 'publish' && <A2aPublishTable />}
                {tab === 'remotes' && <RemoteAgents ref={remotesRef} inlineAdd={false} />}
            </div>
        </div>
    )
}
