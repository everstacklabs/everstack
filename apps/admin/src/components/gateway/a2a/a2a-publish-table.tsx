import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { RuleIcon, SkelRows } from '@everstack/ui/rows'
import { Link } from '@tanstack/react-router'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useTenantDeployments } from '@/hooks/deployments/use-agent-deployments'
import { useA2aPublished, useSetA2aPublished } from '@/hooks/gateway/use-interop'
import { CopyField } from '@/components/gateway/interop/copy-field'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { a2aAgentCardUrl } from '@/lib/interop/client-config'
import { replayMask } from '@/lib/replay-privacy'

const { Button } = ui

export function A2aPublishTable() {
    const agents = useAgents()
    const published = useA2aPublished()
    const deployments = useTenantDeployments()
    const setPublished = useSetA2aPublished()
    const [search, setSearch] = useState('')
    const failed = [agents, published, deployments].filter((query) => query.isError)

    if (failed.length) {
        return (
            <ListEmpty
                icon="lucide:triangle-alert"
                title="Could not check publishing status"
                action={
                    <Button variant="outline" onClick={() => failed.forEach((query) => void query.refetch())}>
                        Try again
                    </Button>
                }
            >
                Check agent and deployment status before changing access.
            </ListEmpty>
        )
    }
    if (!agents.data || !published.data || !deployments.data) {
        return (
            <SkelRows count={4} label="Loading agents" lead="tile" lines={2} trail="icon" flush className="es-rule-b" />
        )
    }
    if (!agents.data.length)
        return (
            <ListEmpty
                icon="lucide:bot"
                title="No agents to publish"
                action={
                    <Button variant="outline" asChild>
                        <Link to="/deployments/agents">Go to agents</Link>
                    </Button>
                }
            >
                Create and deploy an agent to let other A2A clients call it.
            </ListEmpty>
        )
    const deployed = new Set(deployments.data.filter((d) => d.status === 'active').map((d) => d.agentId))
    const rows = agents.data.map((agent) => ({ agent, on: !!published.data[agent.id], active: deployed.has(agent.id) }))
    const publishedCount = rows.filter((r) => r.on).length
    const groups = [
        { title: 'Needs a deployment', rows: rows.filter((r) => r.on && !r.active) },
        { title: 'Published', rows: rows.filter((r) => r.on && r.active) },
        { title: 'Ready to publish', rows: rows.filter((r) => !r.on && r.active) },
        { title: 'Not deployed', rows: rows.filter((r) => !r.on && !r.active) },
    ]
    const q = search.trim().toLowerCase()
    const matches = ({ agent }: (typeof rows)[number]) =>
        [agent.name, agent.description].some((v) => v?.toLowerCase().includes(q))
    return (
        <div {...replayMask}>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
                    <ToolbarSearch
                        compact
                        label="Search agents"
                        placeholder="Search agents"
                        value={search}
                        onChange={setSearch}
                    />
                </div>
            </PageTabsTrailing>
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-[var(--es-edge)] px-4 py-4">
                <div>
                    <h2 className="text-base font-medium text-brand-main-50">
                        {publishedCount} published
                        {groups[0].rows.length > 0 && ', ' + groups[0].rows.length + ' without a deployment'}
                    </h2>
                    <p className="mt-1 text-xs text-brand-main-300">
                        Share the Agent Card URL with an A2A client. It also needs an API key for this workspace.
                    </p>
                </div>

            </div>
            {!rows.some(matches) && (
                <ListEmpty
                    icon="lucide:search"
                    title="No matching agents"
                    action={
                        <Button variant="outline" onClick={() => setSearch('')}>
                            Clear search
                        </Button>
                    }
                />
            )}
            {groups.map((group) => {
                const visible = group.rows.filter(matches)
                if (!visible.length) return null
            })}
        </div>
    )
}
