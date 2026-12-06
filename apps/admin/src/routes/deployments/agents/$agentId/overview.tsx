import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { SkelRows } from '@everstack/ui/rows'
import { formatRelativeTime, formatTimestamp } from '@everstack/utils/functions/datetime'
import { useAgent } from '@/hooks/deployments/use-agents'
import { useSession } from '@/hooks/auth/use-auth'
import {
  AgentLifecycleMode,
  AgentLifecycleStatus,
  AgentMode,
  TaskPermissionMode,
  type AgentDefinition,
} from '@/server/agents'
import { getSandboxInstance } from '@/server/sandbox'
import { agentState } from '@/components/deployments/agents/agent-list'
import { TOOL_CATALOG, WORKFLOW_RUNTIME_TOOLS } from '@/components/deployments/agents/tool-catalog'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import { SettingsGroup, SettingsNote, SettingsRow } from '@/components/deployments/sandbox/settings-rows'
import { replayMask } from '@/lib/replay-privacy'

export const Route = createFileRoute('/deployments/agents/$agentId/overview')({
  component: OverviewRoute,
})

// The overview is one page of rows, the same grid as Sandbox settings: what
// the agent is, its limits, its prompt, how a persistent one came online and
// the tools a run gets. Editing lives behind Edit in the tab row.

function permissionLabel(mode: number | undefined) {
  if (mode === TaskPermissionMode.ALWAYS) return 'Always allow'
  if (mode === TaskPermissionMode.DENY) return 'Always deny'
  return 'Ask first'
}

/**
 * 0 means unset. An unset turn or step limit falls back to a default that
 * depends on how the run starts; an unset tool-call budget is not enforced.
 */
function limitLabel(value: number | undefined, unset: string) {
  return value && value > 0 ? value.toLocaleString() : unset
}

const SANDBOX_RUNTIME_TOOLS = [
  'sandbox_execute',
  'sandbox_shell',
  'sandbox_write_file',
  'sandbox_read_file',
  'sandbox_list_files',
  'sandbox_edit',
  'sandbox_grep',
  'sandbox_glob',
  'sandbox_patch',
  'sandbox_expose_port',
  'sandbox_unexpose_port',
  'sandbox_list_ports',
  'sandbox_list_templates',
  'sandbox_set_template',
  'sandbox_git_clone',
  'schedule_cron',
]

const BROWSER_RUNTIME_TOOLS = [
  'browser_navigate',
  'browser_observe',
  'browser_click',
  'browser_type',
  'browser_screenshot',
  'browser_evaluate',
  'browser_wait',
  'browser_scroll',
  'browser_select',
  'browser_tabs',
]

const TOOL_LABELS = new Map(
  TOOL_CATALOG.flatMap((category) =>
    category.tools.map((tool) => [tool.name, tool.label] as const),
  ),
)

const TOOL_CATEGORIES = new Map(
  TOOL_CATALOG.flatMap((category) =>
    category.tools.map((tool) => [tool.name, category] as const),
  ),
)

function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null
}

function getPredictedRuntimeTools(agent: AgentDefinition | undefined) {
  if (!agent) return []

  const tools = new Set(agent.tools ?? [])
  const config = asRecord(agent.config)
  const sandbox = asRecord(config?.sandbox)
  const browser = asRecord(config?.browser)
  const spawn = asRecord(config?.spawn)
  const fork = asRecord(config?.fork)
  const skills = Array.isArray(config?.skills) ? config.skills : []

  for (const tool of WORKFLOW_RUNTIME_TOOLS) tools.add(tool)
  tools.add('ask_user')

  if (sandbox?.enabled === true) {
    for (const tool of SANDBOX_RUNTIME_TOOLS) tools.add(tool)
  }

  if (sandbox?.enabled === true && browser?.enabled === true) {
    for (const tool of BROWSER_RUNTIME_TOOLS) tools.add(tool)
  }

  if (spawn?.enabled === true) {
    tools.add('spawn_agent')
    tools.add('parallel_tasks')
    if (spawn.async === true) {
      tools.add('check_job')
    }
  }

  if (fork?.enabled === true) {
    tools.add('fork')
  }

  if (sandbox?.enabled === true && skills.length > 0) {
    tools.add('use_skill')
  }

  if (
    typeof sandbox?.git_repo_url === 'string' &&
    sandbox.git_repo_url.trim().length > 0
  ) {
    tools.add('repo_glob')
    tools.add('repo_read_file')
  }

  return Array.from(tools).sort((a, b) => a.localeCompare(b))
}

function toolLabel(toolName: string) {
  return TOOL_LABELS.get(toolName) ?? toolName
}

type StepState = 'complete' | 'current' | 'pending' | 'failed' | 'stopped'

const STEP_WORD: Record<StepState, { label: string; tone: 'ok' | 'warn' | 'bad' | 'idle'; busy?: boolean }> = {
  complete: { label: 'Done', tone: 'ok' },
  current: { label: 'In progress', tone: 'warn', busy: true },
  pending: { label: 'Waiting', tone: 'idle' },
  failed: { label: 'Failed', tone: 'bad' },
  stopped: { label: 'Stopped', tone: 'idle' },
}

function getProvisionSteps(
  agent: AgentDefinition,
  sandboxStatus?: string,
): Array<{ key: string; title: string; description: string; state: StepState }> {
  const lifecycle = agent.lifecycleStatus
  const normalizedSandboxStatus = sandboxStatus?.toLowerCase()
  // A terminated agent was stopped on purpose; only FAILED is a failure.
  const terminal: StepState | null =
    lifecycle === AgentLifecycleStatus.FAILED
      ? 'failed'
      : lifecycle === AgentLifecycleStatus.TERMINATED
        ? 'stopped'
        : null
  const sandboxReady =
    normalizedSandboxStatus === 'running' ||
    ((lifecycle === AgentLifecycleStatus.IDLE ||
      lifecycle === AgentLifecycleStatus.RUNNING ||
      lifecycle === AgentLifecycleStatus.SLEEPING ||
      lifecycle === AgentLifecycleStatus.WAKING) &&
      Boolean(agent.sandboxId))
  const sandboxProvisioning =
    !sandboxReady &&
    (normalizedSandboxStatus === 'pending' ||
      lifecycle === AgentLifecycleStatus.CREATED ||
      lifecycle === AgentLifecycleStatus.PROVISIONING ||
      lifecycle === AgentLifecycleStatus.WAKING)

  return [
    {
      key: 'created',
      title: 'Agent created',
      description: 'Definition saved and persistent runtime requested.',
      state: 'complete',
    },
    {
      key: 'sandbox',
      title: 'Sandbox',
      description: sandboxReady
        ? 'Persistent sandbox is present and reachable.'
        : sandboxProvisioning
          ? 'Creating the long-running sandbox.'
          : 'Waiting for the runtime environment to be created.',
      state: terminal
        ? terminal
        : sandboxReady
          ? 'complete'
          : sandboxProvisioning
            ? 'current'
            : 'pending',
    },
    {
      key: 'networking',
      title: 'Networking',
      description: sandboxReady
        ? lifecycle === AgentLifecycleStatus.PROVISIONING
          ? 'Applying ingress and egress rules before activation.'
          : 'Ingress and egress policies are applied.'
        : 'Configured after the sandbox comes up.',
      state: terminal
        ? terminal
        : sandboxReady
          ? lifecycle === AgentLifecycleStatus.PROVISIONING
            ? 'current'
            : 'complete'
          : 'pending',
    },
  ]
}

function groupToolsByCategory(toolNames: string[]) {
  const groups = new Map<
    string,
    {
      label: string
      description: string
      tools: string[]
    }
  >()

  for (const toolName of toolNames) {
    const category = TOOL_CATEGORIES.get(toolName)
    const key = category?.id ?? 'other'
    const existing = groups.get(key)

    if (existing) {
      existing.tools.push(toolName)
      continue
    }

    groups.set(key, {
      label: category?.label ?? 'Other',
      description:
        category?.description ??
        'Tools inferred at runtime that do not map to a built-in category.',
      tools: [toolName],
    })
  }

  return Array.from(groups.values()).sort((a, b) => {
    if (b.tools.length !== a.tools.length)
      return b.tools.length - a.tools.length
    return a.label.localeCompare(b.label)
  })
}

function OverviewRoute() {
  const { agentId } = Route.useParams()
  const { data: agent, isLoading, error } = useAgent(agentId)
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id ?? ''
  const sandboxId = agent?.sandboxId ?? ''

  const { data: sandboxInstance } = useQuery({
    queryKey: ['agent-overview-sandbox', orgId, sandboxId || null],
    queryFn: () => getSandboxInstance(orgId, sandboxId),
    enabled:
      !!agent &&
      agent?.lifecycleMode === AgentLifecycleMode.PERSISTENT &&
      !!sandboxId &&
      !!orgId,
    refetchInterval:
      agent?.lifecycleStatus === AgentLifecycleStatus.PROVISIONING ||
      agent?.lifecycleStatus === AgentLifecycleStatus.CREATED
        ? 3000
        : false,
    retry: false,
    staleTime: 5000,
  })

  if (!agent) {
    if (!isLoading && error) {
      return <p role="alert" className="p-4 text-[13px] text-danger">Could not load this agent. {error.message}</p>
    }
    return <SkelRows count={8} label="Loading overview" lines={1} meta flush className="es-rule-b" />
  }

  const isPersistent = agent.lifecycleMode === AgentLifecycleMode.PERSISTENT
  const state = agentState(agent)
  const runtimeTools = getPredictedRuntimeTools(agent)
  const runtimeToolGroups = groupToolsByCategory(runtimeTools)
  const configuredTools = agent.tools ?? []
  const provisionSteps = isPersistent ? getProvisionSteps(agent, sandboxInstance?.status) : []
  const promptLines = agent.systemPrompt ? agent.systemPrompt.split('\n').filter(Boolean).length : 0

  return (
    <div className="h-full overflow-y-auto pb-8">
      <SettingsGroup id="agent" title="Agent" hint={agent.description ? <span {...replayMask}>{agent.description}</span> : undefined}>
        <SettingsRow
          label="State"
          note={isPersistent ? 'Persistent: keeps its sandbox between runs' : 'Starts fresh for each run'}
        >
          <StateWord tone={state.tone} busy={state.busy}>{state.label}</StateWord>
          {!agent.enabled && isPersistent && <span className="ml-2 text-brand-main-400">Disabled</span>}
        </SettingsRow>
        <SettingsRow label="Role" note={agent.mode === AgentMode.SUBAGENT ? 'Called by other agents' : undefined}>
          {agent.mode === AgentMode.SUBAGENT ? 'Subagent' : 'Primary'}
          {agent.hidden && <span className="ml-2 text-brand-main-400">Hidden</span>}
        </SettingsRow>
        <SettingsRow label="Model">
          <span className="break-all font-mono">{agent.model || 'Default'}</span>
        </SettingsRow>
        {agent.mentionAlias && (
          <SettingsRow label="Mention">
            <span className="font-mono" {...replayMask}>@{agent.mentionAlias}</span>
          </SettingsRow>
        )}
        <SettingsRow label="Created" note={agent.updatedAt ? `Changed ${formatRelativeTime(agent.updatedAt)}` : undefined}>
          {agent.createdAt ? formatTimestamp(agent.createdAt) : 'Unknown'}
        </SettingsRow>
      </SettingsGroup>

      <SettingsGroup id="limits" title="Limits" hint="How far one run can go.">
        <SettingsRow label="Max turns">{limitLabel(agent.maxTurns, 'Default')}</SettingsRow>
        <SettingsRow label="Tool calls per turn">{limitLabel(agent.maxToolCallsPerTurn, 'No limit')}</SettingsRow>
        <SettingsRow label="Max steps">{limitLabel(agent.maxSteps, 'Default')}</SettingsRow>
        <SettingsRow label="Task permission">{permissionLabel(agent.taskPermissionMode)}</SettingsRow>
        <SettingsRow label="Working directory">
          {agent.workingDirectory ? (
            <span className="break-all font-mono" {...replayMask}>{agent.workingDirectory}</span>
          ) : (
            'Default'
          )}
        </SettingsRow>
      </SettingsGroup>

      <SettingsGroup
        id="prompt"
        title="System prompt"
        hint={agent.systemPrompt ? `${promptLines.toLocaleString()} ${promptLines === 1 ? 'line' : 'lines'}` : undefined}
      >
        {agent.systemPrompt ? (
          <div className="border-b border-[var(--es-edge)] px-4 py-3">
            <pre
              className="max-h-80 overflow-y-auto whitespace-pre-wrap break-words font-sans text-[13px] leading-6 text-brand-main-100"
              {...replayMask}
            >
              {agent.systemPrompt}
            </pre>
          </div>
        ) : (
          <SettingsNote>No system prompt. The agent runs on the model's defaults and the context each run passes in.</SettingsNote>
        )}
      </SettingsGroup>

      {isPersistent && (
        <SettingsGroup id="provisioning" title="Provisioning" hint="A persistent agent comes online in three steps.">
          {provisionSteps.map((step) => {
            const word = STEP_WORD[step.state]
            return (
              <SettingsRow key={step.key} label={step.title} note={step.description}>
                <StateWord tone={word.tone} busy={word.busy}>{word.label}</StateWord>
              </SettingsRow>
            )
          })}
        </SettingsGroup>
      )}

      <SettingsGroup
        id="tools"
        title="Tools"
        hint={
          runtimeTools.length > 0
            ? `${runtimeTools.length.toLocaleString()} predicted for a normal run, from this agent's settings. Web search, memory and messaging can join a live session when they are enabled.`
            : undefined
        }
      >
        {runtimeToolGroups.length === 0 ? (
          <SettingsNote>No tools. This agent has no tools saved and none follow from its settings.</SettingsNote>
        ) : (
          runtimeToolGroups.map((group) => (
            <SettingsRow key={group.label} label={group.label} wide>
              <span className="text-brand-main-100" {...replayMask}>{group.tools.map(toolLabel).join(', ')}</span>
            </SettingsRow>
          ))
        )}
        <SettingsRow label="Saved on the agent" wide>
          {configuredTools.length > 0 ? (
            <span className="break-words font-mono text-brand-main-100" {...replayMask}>{configuredTools.join(', ')}</span>
          ) : (
            <span className="text-brand-main-400">None. The list above is inferred.</span>
          )}
        </SettingsRow>
      </SettingsGroup>
    </div>
  )
}
