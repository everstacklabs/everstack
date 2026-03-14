import { createFileRoute } from '@tanstack/react-router'
import { z } from 'zod'
import { useAgent } from '@/hooks/deployments/use-agents'
import { IdentityEditor, type IdentityKey } from '@/components/deployments/agents/identity-editor'

const settingsSearchSchema = z.object({
    file: z.enum(['soulMd', 'identityMd', 'userMd', 'roleMd'] as const).optional(),
})

export const Route = createFileRoute('/deployments/agents/$agentId/settings')({
    component: SettingsRoute,
    validateSearch: settingsSearchSchema,
})

function SettingsRoute() {
    const { agentId } = Route.useParams()
    const { file } = Route.useSearch()
    const navigate = Route.useNavigate()
    const { data: agent } = useAgent(agentId)

    if (!agent) return null

    return (
        <div className="h-full overflow-hidden px-3 pt-2 pb-2">
            <IdentityEditor
                agentId={agentId}
                identity={agent.identity}
                activeFile={(file ?? 'soulMd') as IdentityKey}
                onFileChange={(f) => navigate({ search: { file: f } })}
            />
        </div>
    )
}
