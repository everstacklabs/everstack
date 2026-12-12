import { ui } from '@everstack/ui'
import { CopyField } from '@/components/gateway/interop/copy-field'
import { SettingsCard, SettingsNote, SettingsRow } from '@/components/deployments/sandbox/settings-rows'
import { useA2aPublished, useSetA2aPublished } from '@/hooks/gateway/use-interop'
import { a2aAgentCardUrl, a2aEndpointUrl } from '@/lib/interop/client-config'

const { Switch } = ui

/**
 * Per-agent A2A publish control, on the agent's A2A tab. Reads like the
 * Overview tab: a titled card opening with the state, then rows. Publishing
 * makes the agent discoverable and callable by external A2A clients (Google
 * ADK and others) as a remote sub-agent. Requires an active deployment.
 */
export function AgentA2aCard({ agentId, hasDeployment }: { agentId: string; hasDeployment: boolean }) {
    const { data: published, isError, refetch } = useA2aPublished()
    const setPublished = useSetA2aPublished()
    const isPublished = published?.[agentId] ?? false

    if (isError) return <p role="alert" className="p-4 text-sm text-brand-main-200">Could not load A2A settings. <button className="underline" onClick={() => void refetch()}>Try again</button></p>

    return (
        <SettingsCard
            id="a2a"
            title="A2A (Agent2Agent)"
            info="Publishing lets external A2A clients, such as Google ADK, use this agent as a remote sub-agent. It needs an active deployment."
            headline={!published ? 'Loading…' : isPublished ? 'Published' : 'Private'}
            sub="Let external A2A clients use this agent as a remote sub-agent."
        >
            <SettingsRow label="Publish via A2A" labelFor="a2a-publish">
                <Switch
                    id="a2a-publish"
                    checked={isPublished}
                    disabled={!published || setPublished.isPending || (!hasDeployment && !isPublished)}
                    onCheckedChange={(checked) => setPublished.mutate({ agentId, enabled: checked })}
                />
            </SettingsRow>

            {!hasDeployment && (
                <SettingsNote tone={isPublished ? 'bad' : undefined}>
                    {isPublished
                        ? 'Published, but it has no active deployment. A2A calls will fail until you deploy it.'
                        : 'This agent needs an active deployment before it can be published over A2A.'}
                </SettingsNote>
            )}

            {isPublished && (
                <>
                    <SettingsRow label="Agent card URL" detail={<div className="mt-1.5"><CopyField value={a2aAgentCardUrl(agentId)} /></div>} />
                    <SettingsRow label="A2A endpoint" detail={<div className="mt-1.5"><CopyField value={a2aEndpointUrl(agentId)} /></div>} />
                </>
            )}
        </SettingsCard>
    )
}
