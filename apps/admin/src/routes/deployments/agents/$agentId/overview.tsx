import { ListEmpty } from '@/components/layout/shell/list-empty'
import type { ReactNode } from 'react'
import { createFileRoute } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { SkelRows } from '@everstack/ui/rows'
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
import { CARD, SettingsCard, SettingsRow, friendlyTime } from '@/components/deployments/sandbox/settings-rows'
import { Bot, Wrench } from 'lucide-react'
import { replayMask } from '@/lib/replay-privacy'

export const Route = createFileRoute('/deployments/agents/$agentId/overview')({
  component: OverviewRoute,
})

// The overview reads like Sandbox settings: a summary card, then a titled
// card per area (runtime and limits, prompt, provisioning, tools), each
// opening with its state in a few words. Editing lives behind Edit in the
// tab row.

/** A protobuf timestamp as a Date. */
function timestampDate(ts: { seconds: bigint | number | string; nanos?: number }) {
  return new Date(Number(ts.seconds) * 1000 + Math.floor((ts.nanos ?? 0) / 1e6))
}

/** A read-only value on the right of a settings row. */
function Value({ children }: { children: ReactNode }) {
  return <span className="text-[13px] text-brand-main-50">{children}</span>
}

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

  const facts = [
    agent.mode === AgentMode.SUBAGENT ? 'Subagent' : 'Primary',
    isPersistent ? 'Persistent' : null,
    agent.hidden ? 'Hidden' : null,
    agent.createdAt ? `created ${friendlyTime(timestampDate(agent.createdAt))}` : null,
  ].filter(Boolean)
  const provisioned = provisionSteps.every((step) => step.state === 'complete')
  const currentStep = provisionSteps.find((step) => step.state !== 'complete')

  return (
    <div className="h-full overflow-y-auto">
      <div className="space-y-7 p-4 pb-10 md:p-6">
        <section aria-label="Summary" className={`${CARD} flex flex-wrap items-center gap-x-4 gap-y-3 p-4 max-sm:items-start`}>
          <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-[var(--es-control-bg)] text-brand-main-300">
            <Bot className="size-4" aria-hidden="true" />
          </span>
          <div className="min-w-0 flex-[1_1_12rem] wrap-anywhere">
            <p className="truncate text-[15px] max-sm:whitespace-normal font-medium text-brand-main-50" {...replayMask}>{agent.name}</p>
            <p className="mt-0.5 text-xs text-brand-main-400">
              {agent.description ? <span {...replayMask}>{agent.description}</span> : facts.join(' · ')}
            </p>
            {agent.description && <p className="mt-0.5 text-xs text-brand-main-400">{facts.join(' · ')}</p>}
          </div>
          <StateWord tone={state.tone} busy={state.busy} className="text-[13px]">{state.label}</StateWord>
          {!agent.enabled && isPersistent && <span className="text-[13px] text-brand-main-400">Disabled</span>}
        </section>

        <div className="grid min-w-0 grid-cols-1 gap-7 xl:grid-cols-2">
          <SettingsCard
            id="runtime"
            title="Runtime"
            info="An unset turn or step limit falls back to a default that depends on how the run starts. An unset tool-call budget is not enforced."
            headline={<span className="font-mono text-[14px]">{agent.model || 'Default model'}</span>}
            sub={isPersistent ? 'Keeps its sandbox between runs' : 'Starts fresh for each run'}
          >
            <SettingsRow label="Max turns"><Value>{limitLabel(agent.maxTurns, 'Default')}</Value></SettingsRow>
            <SettingsRow label="Tool calls per turn"><Value>{limitLabel(agent.maxToolCallsPerTurn, 'No limit')}</Value></SettingsRow>
            <SettingsRow label="Max steps"><Value>{limitLabel(agent.maxSteps, 'Default')}</Value></SettingsRow>
            <SettingsRow label="Task permission"><Value>{permissionLabel(agent.taskPermissionMode)}</Value></SettingsRow>
            <SettingsRow label="Working directory">
              {agent.workingDirectory ? (
                <span className="break-all font-mono text-xs" {...replayMask}>{agent.workingDirectory}</span>
              ) : (
                <Value>Default</Value>
              )}
            </SettingsRow>
            {agent.mentionAlias && (
              <SettingsRow label="Mention">
                <span className="font-mono text-xs" {...replayMask}>@{agent.mentionAlias}</span>
              </SettingsRow>
            )}
          </SettingsCard>

          <SettingsCard
            id="prompt"
            title="System prompt"
            headline={agent.systemPrompt ? `${promptLines.toLocaleString()} ${promptLines === 1 ? 'line' : 'lines'}` : 'No system prompt'}
            sub={agent.systemPrompt ? undefined : "The agent runs on the model's defaults and the context each run passes in."}
          >
            {agent.systemPrompt && (
              <pre
                className="max-h-72 overflow-y-auto whitespace-pre-wrap break-words border-t border-[var(--es-edge)] py-3 font-sans text-[13px] leading-6 text-brand-main-100"
                {...replayMask}
              >
                {agent.systemPrompt}
              </pre>
            )}
          </SettingsCard>

          {isPersistent && (
            <SettingsCard
              id="provisioning"
              title="Provisioning"
              info="A persistent agent comes online in three steps: the record, its sandbox, then networking."
              headline={provisioned ? 'Online' : currentStep ? `${currentStep.title}: ${STEP_WORD[currentStep.state].label.toLowerCase()}` : undefined}
            >
              {provisionSteps.map((step) => {
                const word = STEP_WORD[step.state]
                return (
                  <SettingsRow key={step.key} label={step.title} detail={step.description}>
                    <StateWord tone={word.tone} busy={word.busy} className="text-[13px]">{word.label}</StateWord>
                  </SettingsRow>
                )
              })}
            </SettingsCard>
          )}

          <SettingsCard
            id="tools"
            title="Tools"
            info="Predicted for a normal run, from this agent's settings. Web search, memory and messaging can join a live session when they are enabled."
            headline={runtimeTools.length > 0 ? `${runtimeTools.length.toLocaleString()} ${runtimeTools.length === 1 ? 'tool' : 'tools'}` : 'No tools'}
            sub={configuredTools.length > 0 ? `${configuredTools.length.toLocaleString()} saved on the agent, the rest follow from its settings` : 'None saved on the agent; all follow from its settings'}
          >
            {runtimeToolGroups.length === 0 ? (
              <ListEmpty compact icon={Wrench} title="No tools">
                Add tools in the agent settings to make them available during a run.
              </ListEmpty>
            ) : (
              runtimeToolGroups.map((group) => (
                <SettingsRow
                  key={group.label}
                  label={group.label}
                  detail={<span {...replayMask}>{group.tools.map(toolLabel).join(', ')}</span>}
                >
                  <span className="tabular-nums text-xs text-brand-main-400">{group.tools.length.toLocaleString()}</span>
                </SettingsRow>
              ))
            )}
          </SettingsCard>
        </div>
      </div>
    </div>
  )

}
