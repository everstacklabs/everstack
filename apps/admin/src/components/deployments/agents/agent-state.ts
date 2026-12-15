import { AgentLifecycleMode, AgentLifecycleStatus, type AgentDefinition } from '@everstack/proto/everstack/agents/v1/agents_pb'
import type { SandboxTone } from '@/components/deployments/sandbox/sandbox-model'

type AgentState = { label: string; tone: SandboxTone; busy?: boolean }

const LIFECYCLE_STATE: Record<number, AgentState> = {
    [AgentLifecycleStatus.CREATED]: { label: 'Created', tone: 'idle' },
    [AgentLifecycleStatus.PROVISIONING]: { label: 'Starting', tone: 'warn', busy: true },
    [AgentLifecycleStatus.RUNNING]: { label: 'Running', tone: 'ok' },
    [AgentLifecycleStatus.IDLE]: { label: 'Idle', tone: 'idle' },
    [AgentLifecycleStatus.SLEEPING]: { label: 'Sleeping', tone: 'idle' },
    [AgentLifecycleStatus.WAKING]: { label: 'Waking', tone: 'warn', busy: true },
    [AgentLifecycleStatus.FAILED]: { label: 'Failed', tone: 'bad' },
    [AgentLifecycleStatus.TERMINATED]: { label: 'Terminated', tone: 'idle' },
}

/**
 * What an agent is doing, said as one word: a persistent agent's lifecycle,
 * or how an ephemeral one runs. Disabling an agent does not stop its sandbox,
 * so a persistent agent keeps its lifecycle word; the Enabled switch says the rest.
 */
export function agentState(agent: AgentDefinition): AgentState {
    if (agent.lifecycleMode === AgentLifecycleMode.PERSISTENT) {
        return LIFECYCLE_STATE[agent.lifecycleStatus] ?? { label: 'Persistent', tone: 'idle' }
    }
    if (!agent.enabled) return { label: 'Disabled', tone: 'idle' }
    return { label: 'On demand', tone: 'idle' }
}
