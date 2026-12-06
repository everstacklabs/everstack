import { ui } from '@everstack/ui'
import { ROW_DIVIDER, RuleIcon, SkelRows } from '@everstack/ui/rows'
import { Link } from '@tanstack/react-router'
import { cn } from '@everstack/utils/functions/cn'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useActiveDeploymentAgentIds } from '@/hooks/deployments/use-agent-deployments'
import { useA2aPublished, useSetA2aPublished } from '@/hooks/gateway/use-interop'
import { CopyField } from '@/components/gateway/interop/copy-field'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { a2aAgentCardUrl } from '@/lib/interop/client-config'

const { Button, Switch } = ui

/** Central A2A publish management: a row per agent with a publish toggle and,
 *  for published agents, the Agent Card URL clients connect to. */
export function A2aPublishTable() {
    const agents = useAgents()
    const { data: published } = useA2aPublished()
    const setPublished = useSetA2aPublished()
    const activeIds = useActiveDeploymentAgentIds()

    if (agents.isLoading) {
        return <SkelRows count={4} label="Loading agents" lead="tile" lines={2} trail="icon" flush className="es-rule-b" />
    }
    if (agents.error) {
        return (
            <ListEmpty icon="lucide:triangle-alert" title="Could not load agents">
                {agents.error.message}
            </ListEmpty>
        )
    }

    const rows = agents.data ?? []
    if (rows.length === 0) {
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
                Publish an agent over A2A so external A2A clients, such as Google ADK, can use it as a remote sub-agent.
            </ListEmpty>
        )
    }

    const publishedRows = rows.filter((a) => published?.[a.id])

    return (
        <div>
            <p className="px-4 py-3 text-xs leading-5 text-brand-main-300 es-rule-b">
                Publish agents over A2A so external A2A clients, such as Google ADK, can use them as remote sub-agents.
            </p>
            <ul className={cn(ROW_DIVIDER, 'es-rule-b')} aria-label="Agents">
                {rows.map((a) => {
                    const on = published?.[a.id] ?? false
                    const deployed = activeIds.has(a.id)
                })}
            </ul>

            {publishedRows.length > 0 ? (
                <section className="space-y-3 px-4 py-4" aria-label="Agent Card URLs">
                    <h2 className="text-xs font-medium text-brand-main-300">Agent Card URLs</h2>
                    {publishedRows.map((a) => (
                        <div key={a.id} className="space-y-1">
                            <span className="text-xs text-brand-main-400">{a.name}</span>
                            <CopyField value={a2aAgentCardUrl(a.id)} />
                        </div>
                    ))}
                </section>
            ) : null}
        </div>
    )
}
