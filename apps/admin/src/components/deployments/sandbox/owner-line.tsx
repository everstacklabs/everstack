import type { ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { Bot, Route as RouteIcon } from 'lucide-react'
import { useAgent, useAgentSessionLookup } from '@/hooks/deployments/use-agents'
import type { SandboxInstance } from '@/server/sandbox'

const LINK = 'shrink-0 text-brand-main-100 underline decoration-[var(--es-edge-strong)] underline-offset-4 hover:text-brand-main-50'
const CHIP = 'inline-flex h-6 shrink-0 items-center gap-1.5 rounded-md px-2 text-[13px] font-medium'

// Who a sandbox belongs to. A persistent agent sandbox records its agent;
// any other sandbox may have been started by an agent run, which we only
// learn by looking its session id up as an agent session. When neither
// holds, there is no owner to show and the line is omitted.
export function OwnerLine({ instance }: { instance: SandboxInstance }) {
    const ownerAgentId = instance.agentId
    const agent = useAgent(ownerAgentId ?? '')
    const run = useAgentSessionLookup(ownerAgentId ? undefined : instance.sessionId)

    if (ownerAgentId) {
        return (
            <Band>
                <span className={`${CHIP} bg-[var(--es-control-bg)] text-brand-main-100`}>
                    <Bot className="size-3.5" aria-hidden="true" />
                    {agent.data?.name || 'Agent'}
                </span>
                <span>owns this sandbox and keeps it between runs.</span>
                <Link to="/deployments/agents/$agentId/settings" params={{ agentId: ownerAgentId }} className={LINK}>
                    Open agent
                </Link>
            </Band>
        )
    }

    const session = run.data
    if (!session?.agentId) return null
    return (
        <Band>
            <span className={`${CHIP} bg-[var(--es-control-bg)] text-brand-main-100`}>
                <RouteIcon className="size-3.5" aria-hidden="true" />
                Agent run
            </span>
            <span>An agent started this sandbox for one of its runs.</span>
            <Link
                to="/observability/traces"
                search={{ sessionId: instance.sessionId, live: 'false', range: 'custom', from: runWindowStart(instance), to: new Date().toISOString() }}
                className={LINK}
            >
                View the run’s traces
            </Link>
        </Band>
    )
}

// The traces page defaults to the last 15 live minutes; pin the window to
// the sandbox's life (from a minute before it was created) so older runs show.
function runWindowStart(instance: SandboxInstance): string {
    const created = Date.parse(instance.createdAt)
    return new Date((Number.isNaN(created) ? Date.now() - 86_400_000 : created) - 60_000).toISOString()
}

function Band({ children }: { children: ReactNode }) {
    return (
        <div className="flex min-h-12 shrink-0 flex-wrap items-center gap-x-2.5 gap-y-1 border-b border-[var(--es-edge)] px-4 py-2.5 text-[13px] text-brand-main-400">
            {children}
        </div>
    )
}
