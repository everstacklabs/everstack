import { createFileRoute } from '@tanstack/react-router'
import { useAgent } from '@/hooks/deployments/use-agents'
import {
  AgentLifecycleMode,
  AgentLifecycleStatus,
  AgentMode,
  TaskPermissionMode,
  type AgentDefinition,
} from '@/server/agents'
import { LIFECYCLE_STATUS_META } from '@/components/deployments/agents/lifecycle-status-badge'
import { Loader } from '@everstack/ui/components'
import { getSandboxInstance } from '@/server/sandbox'
import { useSession } from '@/hooks/auth/use-auth'
import { formatTimestamp } from '@everstack/utils/functions/index'
import type { ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import {
  CheckCircle2,
  Bot,
  BrainCircuit,
  Clock3,
  FileText,
  Gauge,
  Hammer,
  LoaderCircle,
  MessageSquareText,
  Network,
  Server,
  Sparkles,
  XCircle,
} from 'lucide-react'
import { TOOL_CATALOG, WORKFLOW_RUNTIME_TOOLS } from '@/components/deployments/agents/tool-catalog'

export const Route = createFileRoute('/deployments/agents/$agentId/overview')({
  component: OverviewRoute,
})

function ConfigField({
  label,
  value,
  mono,
}: {
  label: string
  value: string
  mono?: boolean
}) {
  return (
    <div className="flex items-start justify-between gap-3 rounded border border-brand-main-600 bg-brand-main-900/50 px-3 py-2.5">
      <div className="text-[10px] uppercase tracking-wide text-white/40 light:text-black/40">
        {label}
      </div>
      <div
        className={`text-sm text-right text-brand-main-100 ${mono ? 'font-mono' : ''}`}
      >
        {value}
      </div>
    </div>
  )
}

function StatCard({
  label,
  value,
  mono,
}: {
  label: string
  value: string
  mono?: boolean
}) {
  return (
    <div className="rounded border border-brand-main-600 bg-brand-main-900/50 px-4 py-3">
      <div className="text-[10px] uppercase tracking-wide text-white/40 light:text-black/40">
        {label}
      </div>
      <div
        className={`mt-2 text-sm text-white light:text-brand-main-50 ${mono ? 'font-mono' : 'font-medium'}`}
      >
        {value}
      </div>
    </div>
  )
}

function SectionCard({
  title,
  description,
  icon: Icon,
  children,
}: {
  title: string
  description: string
  icon: typeof Bot
  children: ReactNode
}) {
  return (
    <section className="rounded border border-brand-main-600 bg-brand-main-900/50 p-4">
      <div className="mb-4 flex items-start gap-3">
        <div className="rounded border border-brand-secondary-500/30 bg-brand-secondary-600/15 p-2 text-brand-secondary-300">
          <Icon className="h-4 w-4" />
        </div>
        <div>
          <div className="text-sm font-medium text-white light:text-brand-main-50">{title}</div>
          <div className="text-xs text-white/50 light:text-black/50">{description}</div>
        </div>
      </div>
      {children}
    </section>
  )
}

function StatusPill({
  className,
  children,
}: {
  className: string
  children: ReactNode
}) {
  return (
    <span
      className={`inline-flex items-center rounded-full px-2.5 py-1 text-[11px] font-medium ${className}`}
    >
      {children}
    </span>
  )
}

function modeLabel(mode: number | undefined) {
  return mode === AgentMode.SUBAGENT ? 'Subagent' : 'Primary'
}

function permissionLabel(mode: number | undefined) {
  if (mode === TaskPermissionMode.ALWAYS) return 'Always allow'
  if (mode === TaskPermissionMode.DENY) return 'Always deny'
  return 'Ask first'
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

type StepState = 'complete' | 'current' | 'pending' | 'failed'


function stepCardClass(state: StepState) {
  if (state === 'complete') {
    return 'border-success-border bg-success-surface'
  }
  if (state === 'current') {
    return 'border-brand-secondary-500/30 bg-brand-secondary-600/10'
  }
  if (state === 'failed') {
    return 'border-danger-border bg-danger-surface'
  }
  return 'border-brand-main-600 bg-brand-main-900/40'
}

function getProvisionStepState(
  agent: AgentDefinition,
  sandboxStatus?: string,
): Array<{
  key: string
  title: string
  description: string
  state: StepState
  icon: typeof Bot
}> {
  const lifecycle = agent.lifecycleStatus
  const normalizedSandboxStatus = sandboxStatus?.toLowerCase()
  const terminalFailure =
    lifecycle === AgentLifecycleStatus.FAILED ||
    lifecycle === AgentLifecycleStatus.TERMINATED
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
      icon: Bot,
    },
    {
      key: 'sandbox',
      title: 'Sandbox provisioned',
      description: sandboxReady
        ? 'Persistent sandbox is present and reachable.'
        : sandboxProvisioning
          ? 'Creating the long-running sandbox environment.'
          : 'Waiting for the runtime environment to be created.',
      state: terminalFailure
        ? 'failed'
        : sandboxReady
          ? 'complete'
          : sandboxProvisioning
            ? 'current'
            : 'pending',
      icon: Server,
    },
    {
      key: 'networking',
      title: 'Networking ready',
      description: sandboxReady
        ? lifecycle === AgentLifecycleStatus.PROVISIONING
          ? 'Applying ingress and egress rules before activation.'
          : 'Ingress and egress policies are applied.'
        : 'Networking is configured after the sandbox comes up.',
      state: terminalFailure
        ? 'failed'
        : sandboxReady
          ? lifecycle === AgentLifecycleStatus.PROVISIONING
            ? 'current'
            : 'complete'
          : 'pending',
      icon: Network,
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
  const { data: agent } = useAgent(agentId)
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
    return (
      <div className="flex-1 flex items-center justify-center h-full">
        <Loader loaderText="Loading overview..." />
      </div>
    )
  }

  const isPersistent = agent.lifecycleMode === AgentLifecycleMode.PERSISTENT
  const lifecycleLabel = isPersistent
    ? (LIFECYCLE_STATUS_META[agent.lifecycleStatus]?.label ?? 'Created')
    : 'Ephemeral'
  const promptLineCount = agent.systemPrompt
    ? agent.systemPrompt.split('\n').filter(Boolean).length
    : 0
  const runtimeTools = getPredictedRuntimeTools(agent)
  const runtimeToolGroups = groupToolsByCategory(runtimeTools)
  const configuredTools = agent.tools ?? []
  const provisionSteps = isPersistent
    ? getProvisionStepState(agent, sandboxInstance?.status)
    : []

}
