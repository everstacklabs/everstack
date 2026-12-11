import { createFileRoute, Link } from '@tanstack/react-router'
import { z } from 'zod'
import { useEffect, useMemo, useState, type ReactNode } from 'react'
import {
  AlertTriangle,
  Bot,
  CheckCircle2,
  Loader2,
  Pencil,
  RotateCcw,
  Trash2,
} from 'lucide-react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import {
  AgentLifecycleMode,
  AgentLifecycleStatus,
  AgentLinkType,
  TaskPermissionMode,
  type AgentDefinition,
  type AgentLink,
} from '@/server/agents'
import {
  useAgent,
  useAgentCapabilities,
  useAgentLinks,
  useAgents,
  useCreateAgentLink,
  useDeleteAgent,
  useDeleteAgentLink,
  useSessions,
  useUpdateAgent,
} from '@/hooks/deployments/use-agents'
import {
  useAgentMemories,
  useDeactivateAgentMemory,
} from '@/hooks/deployments/use-agent-memories'
import { useSandboxInstances } from '@/hooks/deployments/use-sandbox'
import {
  IDENTITY_FILES,
  IdentityEditor,
  type IdentityKey,
} from '@/components/deployments/agents/identity-editor'
import { AgentFormDialog } from '@/components/deployments/agents'
import { LifecycleStatusBadge } from '@/components/deployments/agents/lifecycle-status-badge'
import { agentState } from '@/components/deployments/agents/agent-list'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import {
  CARD,
  SETTINGS_LINK,
  SettingsCard,
  SettingsRow,
  SettingsSelect,
  friendlyTime,
} from '@/components/deployments/sandbox/settings-rows'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { replayMask } from '@/lib/replay-privacy'
import { SkelRows } from '@everstack/ui/rows'

const {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
  Badge,
  Button,
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
  Textarea,
} = ui

const settingsSearchSchema = z.object({
  section: z
    .enum([
      'identity',
      'runtime',
      'memory',
      'environment',
      'collaboration',
      'governance',
      'diagnostics',
      'danger',
    ] as const)
    .optional(),
  file: z
    .enum(['soulMd', 'identityMd', 'userMd', 'roleMd'] as const)
    .optional(),
})

export const Route = createFileRoute('/deployments/agents/$agentId/settings')({
  component: SettingsRoute,
  validateSearch: settingsSearchSchema,
})

type SettingsSection = NonNullable<
  z.infer<typeof settingsSearchSchema>['section']
>

type JsonObject = { [key: string]: JsonValue }
type JsonValue = number | string | boolean | null | JsonObject | JsonValue[]
type AgentConfig = JsonObject

// Settings for one agent read like Sandbox settings: a summary of the
// agent, then a titled card per area (identity, runtime, memory,
// environment, collaboration, governance, diagnostics, danger zone).
// Each form card keeps its own Save, so a card saves exactly what it
// shows. Old links that name a section scroll to its card.

const panelClass =
  'rounded border border-brand-main-600 bg-brand-main-900/50'
const inputClass = 'bg-brand-main-900/60 border-brand-main-600 text-zinc-200 light:text-zinc-800'
const selectTriggerClass =
  'bg-brand-main-900/60 border-brand-main-600 text-zinc-200 light:text-zinc-800'
const selectContentClass =
  'bg-brand-main-900 border-brand-main-600 text-zinc-200 light:text-zinc-800'
const brandActionButtonClass =
  'h-8 gap-1.5 px-3 text-xs border-brand-main-600 text-zinc-400 light:text-zinc-600 hover:text-white light:hover:text-brand-main-50'
const brandPrimaryButtonClass = 'h-8 gap-1.5 px-3 text-xs'

/** The cards in page order, for the loading state. */
const SECTION_TITLES: { id: SettingsSection; title: string; wide?: boolean }[] = [
  { id: 'identity', title: 'Identity', wide: true },
  { id: 'runtime', title: 'Runtime policy' },
  { id: 'memory', title: 'Memory policy' },
  { id: 'environment', title: 'Environment', wide: true },
  { id: 'collaboration', title: 'Collaboration' },
  { id: 'governance', title: 'Governance' },
  { id: 'diagnostics', title: 'Diagnostics', wide: true },
  { id: 'danger', title: 'Danger zone' },
]

function SettingsRoute() {
  const { agentId } = Route.useParams()
  const { section, file } = Route.useSearch()
  const navigate = Route.useNavigate()
  const { data: agent, isLoading, error } = useAgent(agentId)
  const canEdit = usePermissions().can('resource:edit')
  const [editOpen, setEditOpen] = useState(false)
  const loaded = !!agent

  // A link that names a section lands on its card.
  useEffect(() => {
    if (loaded && section) document.getElementById(section)?.scrollIntoView({ block: 'start' })
  }, [loaded, section])

  if (!agent) {
    if (!isLoading && error) {
      return <p role="alert" className="p-4 text-[13px] text-danger">Could not load this agent. {error.message}</p>
    }
    return <SettingsSkeleton />
  }

  return (
    <div className="h-full min-h-0 overflow-y-auto">
      <div className="space-y-7 p-4 pb-10 md:p-6">
        <SummaryCard agent={agent} canEdit={canEdit} onEdit={() => setEditOpen(true)} />
        <IdentityCard
          agent={agent}
          canEdit={canEdit}
          activeFile={(file ?? 'soulMd') as IdentityKey}
          onFileChange={(nextFile) =>
            navigate({ search: (prev) => ({ ...prev, file: nextFile }), replace: true })
          }
        />
        <div className="grid gap-7 lg:grid-cols-2">
          <RuntimeCard agent={agent} canEdit={canEdit} />
          <MemoryCard agent={agent} canEdit={canEdit} />
          <section id="environment" className="scroll-mt-4 lg:col-span-2">
            <EnvironmentPanel agent={agent} onEdit={() => setEditOpen(true)} />
          </section>
          <section id="collaboration" className="scroll-mt-4 lg:col-span-2"><CollaborationPanel agent={agent} /></section>
          <section id="governance" className="scroll-mt-4 lg:col-span-2"><GovernancePanel agent={agent} /></section>
          <section id="diagnostics" className="scroll-mt-4 lg:col-span-2"><DiagnosticsPanel agent={agent} /></section>
          <section id="danger" className="scroll-mt-4 lg:col-span-2"><DangerZonePanel agent={agent} /></section>
        </div>
      </div>

      <AgentFormDialog
        open={editOpen}
        onOpenChange={setEditOpen}
        agent={agent}
      />
    </div>
  )
}

/** Real titles over placeholder rows: only the data waits. */
function SettingsSkeleton() {
  return (
    <div className="h-full min-h-0 overflow-y-auto">
      <div className="space-y-7 p-4 pb-10 md:p-6">
        <div className={`${CARD} px-4 py-3`}>
          <SkelRows bare count={1} lead="tile" label="Loading agent" />
        </div>
        <div className="grid gap-7 lg:grid-cols-2">
          {SECTION_TITLES.map((item) => (
            <div key={item.id} className={item.wide ? 'lg:col-span-2' : undefined}>
              <SettingsCard id={item.id} title={item.title}>
                <SkelRows bare count={3} lines={1} lead="none" trail="text" label="Loading settings" className="py-3" />
              </SettingsCard>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}

function SummaryCard({ agent, canEdit, onEdit }: { agent: AgentDefinition; canEdit: boolean; onEdit: () => void }) {
  const state = agentState(agent)
  const isPersistent = agent.lifecycleMode === AgentLifecycleMode.PERSISTENT
  const facts = [
    agent.model || 'Default model',
    isPersistent ? 'Persistent' : 'Ephemeral',
    agent.createdAt ? `created ${friendlyTime(timestampDate(agent.createdAt))}` : null,
  ].filter(Boolean)
  return (
    <section aria-label="Summary" className={`${CARD} flex flex-wrap items-center gap-x-4 gap-y-2 p-4`}>
      <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-[var(--es-control-bg)] text-brand-main-300">
        <Bot className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-1">
        <p className="truncate text-[15px] font-medium text-brand-main-50" {...replayMask}>{agent.name}</p>
        <p className="mt-0.5 text-xs text-brand-main-400" {...replayMask}>{facts.join(' · ')}</p>
      </div>
      <StateWord tone={state.tone} busy={state.busy} className="text-[13px]">{state.label}</StateWord>
      {!agent.enabled && <span className="text-[13px] text-brand-main-400">Disabled</span>}
      {canEdit && (
        <Button type="button" size="sm" variant="outline" onClick={onEdit}>
          Edit basic details
        </Button>
      )}
    </section>
  )
}

/** A protobuf timestamp as a Date. */
function timestampDate(ts: { seconds: bigint | number | string; nanos?: number }) {
  return new Date(Number(ts.seconds) * 1000 + Math.floor((ts.nanos ?? 0) / 1e6))
}

function IdentityCard({
  agent,
  canEdit,
  activeFile,
  onFileChange,
}: {
  agent: AgentDefinition
  canEdit: boolean
  activeFile: IdentityKey
  onFileChange: (file: IdentityKey) => void
}) {
  const written = IDENTITY_FILES.filter((item) => agent.identity?.[item.key]?.trim()).length
  return (
    <SettingsCard
      id="identity"
      title="Identity"
      info="Long-form files the agent reads as its self, role and user context. Cmd or Ctrl+S saves while the editor has focus."
      headline={written === 0 ? 'No identity files yet' : `${written} of ${IDENTITY_FILES.length} files written`}
      sub={canEdit ? undefined : 'Your role can read these files but not change them.'}
    >
      <div className="h-[520px] border-t border-[var(--es-edge)] py-3">
        <IdentityEditor
          agentId={agent.id}
          identity={agent.identity}
          activeFile={activeFile}
          onFileChange={onFileChange}
          canEdit={canEdit}
        />
      </div>
    </SettingsCard>
  )
}

/** A text or number field on the right of a settings row. */
function RowInput({
  id,
  value,
  onChange,
  placeholder,
  canEdit,
  type = 'text',
  mono = false,
  wide = false,
}: {
  /** Matches the row's labelFor, which names the field. */
  id: string
  value: string
  onChange: (value: string) => void
  placeholder: string
  canEdit: boolean
  type?: 'text' | 'number'
  mono?: boolean
  wide?: boolean
}) {
  return (
    <Input
      type={type}
      min={type === 'number' ? 0 : undefined}
      value={value}
      onChange={(event) => onChange(event.target.value)}
      placeholder={placeholder}
      disabled={!canEdit}
      id={id}
      title={canEdit ? undefined : 'Your role can view these settings but not change them.'}
      className={`h-8 text-xs ${wide ? 'w-64' : 'w-48'} ${mono ? 'font-mono' : ''}`}
      {...(mono ? replayMask : {})}
    />
  )
}

/** A card's Save, in its title row; hidden for a role that can't edit. */
function SaveButton({ canEdit, saving, onSave }: { canEdit: boolean; saving: boolean; onSave: () => void }) {
  if (!canEdit) return null
  return (
    <Button type="button" size="sm" variant="outline" disabled={saving} onClick={onSave}>
      {saving ? 'Saving…' : 'Save'}
    </Button>
  )
}

const PERMISSION_OPTIONS: { value: string; label: string }[] = [
  { value: 'ask', label: 'Ask first' },
  { value: 'always', label: 'Always allow' },
  { value: 'deny', label: 'Always deny' },
]

const PERMISSION_DETAIL: Record<string, string> = {
  ask: 'Asks before risky task work.',
  always: 'Runs configured tasks without asking.',
  deny: 'Refuses task execution.',
}

function disabledRuntimeToolsOf(agent: AgentDefinition): string[] {
  const config = cloneConfig(agent.config)
  return Array.isArray(config.disabled_runtime_tools)
    ? (config.disabled_runtime_tools as unknown[]).filter(isString)
    : []
}

function RuntimeCard({ agent, canEdit }: { agent: AgentDefinition; canEdit: boolean }) {
  const updateMutation = useUpdateAgent()
  const savedDisabledTools = disabledRuntimeToolsOf(agent).join(', ')
  const [permissionMode, setPermissionMode] = useState(
    taskPermissionEnumToValue(agent.taskPermissionMode),
  )
  const [maxSteps, setMaxSteps] = useState(
    agent.maxSteps != null && agent.maxSteps > 0 ? String(agent.maxSteps) : '',
  )
  const [maxTurns, setMaxTurns] = useState(
    agent.maxTurns > 0 ? String(agent.maxTurns) : '',
  )
  const [maxToolCalls, setMaxToolCalls] = useState(
    agent.maxToolCallsPerTurn > 0 ? String(agent.maxToolCallsPerTurn) : '',
  )
  const [workingDirectory, setWorkingDirectory] = useState(
    agent.workingDirectory ?? '',
  )
  const [disabledRuntimeTools, setDisabledRuntimeTools] = useState(savedDisabledTools)

  // Every card stays mounted, so when the agent changes elsewhere (Edit
  // basic details, another tab) the fields follow the saved values instead
  // of writing a stale copy back on the next Save.
  useEffect(() => {
    setPermissionMode(taskPermissionEnumToValue(agent.taskPermissionMode))
    setMaxSteps(agent.maxSteps != null && agent.maxSteps > 0 ? String(agent.maxSteps) : '')
    setMaxTurns(agent.maxTurns > 0 ? String(agent.maxTurns) : '')
    setMaxToolCalls(agent.maxToolCallsPerTurn > 0 ? String(agent.maxToolCallsPerTurn) : '')
    setWorkingDirectory(agent.workingDirectory ?? '')
    setDisabledRuntimeTools(savedDisabledTools)
  }, [
    agent.taskPermissionMode,
    agent.maxSteps,
    agent.maxTurns,
    agent.maxToolCallsPerTurn,
    agent.workingDirectory,
    savedDisabledTools,
  ])

  const handleSave = async () => {
    const nextConfig = cloneConfig(agent.config)
    const disabledTools = disabledRuntimeTools
      .split(',')
      .map((tool) => tool.trim())
      .filter(Boolean)
    if (disabledTools.length > 0) {
      nextConfig.disabled_runtime_tools = disabledTools
    } else {
      delete nextConfig.disabled_runtime_tools
    }

    try {
      await updateMutation.mutateAsync({
        id: agent.id,
        tools: agent.tools ?? [],
        config: nextConfig,
        taskPermissionMode: taskPermissionValueToEnum(permissionMode),
        maxSteps: parseOptionalInt(maxSteps),
        maxTurns: parseOptionalInt(maxTurns),
        maxToolCallsPerTurn: parseOptionalInt(maxToolCalls),
        workingDirectory: workingDirectory.trim() || undefined,
      })
      toast.success('Runtime policy updated')
    } catch (error) {
      toast.error(
        error instanceof Error
          ? `Failed to update runtime policy: ${error.message}`
          : 'Failed to update runtime policy',
      )
    }
  }

  const toolCount = agent.tools?.length ?? 0
  return (
    <SettingsCard
      id="runtime"
      title="Runtime policy"
      info="How much autonomy the agent has while it works. Empty limits fall back to the defaults for how a run starts. Changes apply when you press Save."
      action={<SaveButton canEdit={canEdit} saving={updateMutation.isPending} onSave={handleSave} />}
      headline={permissionLabel(agent.taskPermissionMode)}
      sub={`${toolCount.toLocaleString()} basic ${toolCount === 1 ? 'tool' : 'tools'} · ${lifecycleModeLabel(agent.lifecycleMode)}`}
    >
      <SettingsRow label="Task permission" detail={PERMISSION_DETAIL[permissionMode]}>
        <SettingsSelect
          label="Task permission"
          value={permissionMode}
          options={PERMISSION_OPTIONS}
          onChange={setPermissionMode}
          disabled={!canEdit}
          title={canEdit ? undefined : 'Your role can view these settings but not change them.'}
        />
      </SettingsRow>
      <SettingsRow label="Max steps" labelFor="agent-max-steps">
        <RowInput id="agent-max-steps" type="number" value={maxSteps} onChange={setMaxSteps} placeholder="Default" canEdit={canEdit} />
      </SettingsRow>
      <SettingsRow label="Max turns" labelFor="agent-max-turns">
        <RowInput id="agent-max-turns" type="number" value={maxTurns} onChange={setMaxTurns} placeholder="Default" canEdit={canEdit} />
      </SettingsRow>
      <SettingsRow label="Tool calls per turn" labelFor="agent-tool-calls-per-turn">
        <RowInput id="agent-tool-calls-per-turn" type="number" value={maxToolCalls} onChange={setMaxToolCalls} placeholder="Default" canEdit={canEdit} />
      </SettingsRow>
      <SettingsRow label="Working directory" labelFor="agent-working-directory">
        <RowInput id="agent-working-directory" value={workingDirectory} onChange={setWorkingDirectory} placeholder="/workspace" canEdit={canEdit} mono />
      </SettingsRow>
      <SettingsRow
        label="Disabled runtime tools"
        detail="Comma separated. Turns off tools the platform adds; the basic tools stay in Edit basic details."
        labelFor="agent-disabled-runtime-tools"
      >
        <RowInput
          id="agent-disabled-runtime-tools"
          value={disabledRuntimeTools}
          onChange={setDisabledRuntimeTools}
          placeholder="shell, browser, memory_store"
          canEdit={canEdit}
          mono
        />
      </SettingsRow>
    </SettingsCard>
  )
}

const SCOPE_OPTIONS = [
  { value: 'agent', label: 'Agent' },
  { value: 'user', label: 'User' },
  { value: 'global', label: 'Global' },
]

function MemoryCard({ agent, canEdit }: { agent: AgentDefinition; canEdit: boolean }) {
  const updateMutation = useUpdateAgent()
  const { data: memories = [], isLoading: memoriesLoading } = useAgentMemories(agent.id, {
    activeOnly: true,
    limit: 50,
  })
  const memoryConfig = agent.memoryConfig
  const [enabled, setEnabled] = useState(memoryConfig?.enabled ?? false)
  const [scope, setScope] = useState(memoryConfig?.scope || 'agent')
  const [autoRetrieve, setAutoRetrieve] = useState(
    memoryConfig?.autoRetrieve ?? true,
  )
  const [autoExtract, setAutoExtract] = useState(
    memoryConfig?.autoExtract ?? false,
  )
  const [topK, setTopK] = useState(
    memoryConfig?.autoRetrieveTopK
      ? String(memoryConfig.autoRetrieveTopK)
      : '10',
  )

  // Follow the saved policy when it changes elsewhere; see RuntimeCard.
  useEffect(() => {
    setEnabled(memoryConfig?.enabled ?? false)
    setScope(memoryConfig?.scope || 'agent')
    setAutoRetrieve(memoryConfig?.autoRetrieve ?? true)
    setAutoExtract(memoryConfig?.autoExtract ?? false)
    setTopK(memoryConfig?.autoRetrieveTopK ? String(memoryConfig.autoRetrieveTopK) : '10')
  }, [
    memoryConfig?.enabled,
    memoryConfig?.scope,
    memoryConfig?.autoRetrieve,
    memoryConfig?.autoExtract,
    memoryConfig?.autoRetrieveTopK,
  ])

  const memoryCounts = useMemo(() => {
    return memories.reduce<Record<string, number>>((acc, memory) => {
      acc[memory.memoryType] = (acc[memory.memoryType] ?? 0) + 1
      return acc
    }, {})
  }, [memories])

  const handleSave = async () => {
    try {
      await updateMutation.mutateAsync({
        id: agent.id,
        tools: agent.tools ?? [],
        memoryConfig: {
          enabled,
          scope,
          autoRetrieve,
          autoRetrieveTopK: parseOptionalInt(topK) ?? 10,
          autoExtract,
        },
      })
      toast.success('Memory policy updated')
    } catch (error) {
      toast.error(
        error instanceof Error
          ? `Failed to update memory policy: ${error.message}`
          : 'Failed to update memory policy',
      )
    }
  }

  const savedScope = memoryConfig?.scope || 'agent'
  const countWords = [
    [memoryCounts.fact ?? 0, 'fact', 'facts'],
    [memoryCounts.instruction ?? 0, 'instruction', 'instructions'],
    [memoryCounts.session_summary ?? 0, 'summary', 'summaries'],
    [memoryCounts.document ?? 0, 'document', 'documents'],
  ] as const
  return (
    <SettingsCard
      id="memory"
      title="Memory policy"
      info="What the agent recalls on its own and what it writes back to long-term memory. Changes apply when you press Save."
      action={<SaveButton canEdit={canEdit} saving={updateMutation.isPending} onSave={handleSave} />}
      headline={memoryConfig?.enabled ? `On, ${savedScope} scope` : 'Off'}
      sub={memoryConfig?.enabled ? 'The agent keeps long-term memory between sessions.' : 'The agent starts each session without long-term memory.'}
    >
      <SettingsRow label="Persistent memory" detail="Lets the agent use long-term memory entries.">
        <Switch checked={enabled} onCheckedChange={setEnabled} disabled={!canEdit} aria-label="Persistent memory" title={canEdit ? undefined : 'Your role can view these settings but not change them.'} />
      </SettingsRow>
      <SettingsRow label="Recall before each turn" detail="Adds relevant memories to the prompt before a turn.">
        <Switch checked={autoRetrieve} onCheckedChange={setAutoRetrieve} disabled={!canEdit} aria-label="Recall before each turn" title={canEdit ? undefined : 'Your role can view these settings but not change them.'} />
      </SettingsRow>
      <SettingsRow label="Save from finished sessions" detail="Writes useful facts and instructions when a session completes.">
        <Switch checked={autoExtract} onCheckedChange={setAutoExtract} disabled={!canEdit} aria-label="Save from finished sessions" title={canEdit ? undefined : 'Your role can view these settings but not change them.'} />
      </SettingsRow>
      <SettingsRow label="Scope">
        <SettingsSelect
          label="Scope"
          value={scope}
          options={SCOPE_OPTIONS}
          onChange={setScope}
          disabled={!canEdit}
          title={canEdit ? undefined : 'Your role can view these settings but not change them.'}
        />
      </SettingsRow>
      <SettingsRow label="Memories recalled per turn" labelFor="agent-memories-recalled-per-turn">
        <RowInput id="agent-memories-recalled-per-turn" type="number" value={topK} onChange={setTopK} placeholder="10" canEdit={canEdit} />
      </SettingsRow>
      <SettingsRow
        label="Active entries"
        detail={memoriesLoading ? 'Counting…' : countWords.map(([n, one, many]) => `${n.toLocaleString()} ${n === 1 ? one : many}`).join(', ')}
      >
        <span className="tabular-nums text-[13px] text-brand-main-50">{memoriesLoading ? '' : memories.length.toLocaleString()}</span>
        <Link to="/deployments/agents/$agentId/memory" params={{ agentId: agent.id }} className={SETTINGS_LINK}>
          Inspect
        </Link>
      </SettingsRow>
    </SettingsCard>
  )
}

type SandboxMode = 'new' | 'existing'

function EnvironmentPanel({
  agent,
  onEdit,
}: {
  agent: AgentDefinition
  onEdit: () => void
}) {
  const sandbox = agent.sandboxConfig
  const envVarCount = Object.keys(sandbox?.envVars ?? {}).length
  const updateMutation = useUpdateAgent()
  const runningSandboxesOpts = useMemo(
    () => ({ status: 'running' as const, limit: 100 }),
    [],
  )
  const { data: runningSandboxes } = useSandboxInstances(runningSandboxesOpts)

  // Seed staged state from the agent's current sandbox config. Edits stay
  // local until the user confirms via the Apply & restart flow.
  const initialMode: SandboxMode = sandbox?.linkedSessionId
    ? 'existing'
    : 'new'
  const [mode, setMode] = useState<SandboxMode>(initialMode)
  const [linkedSessionId, setLinkedSessionId] = useState(
    sandbox?.linkedSessionId ?? '',
  )
  const [image, setImage] = useState(sandbox?.image ?? '')
  const [cpuLimit, setCpuLimit] = useState(
    sandbox?.cpuLimit ? String(sandbox.cpuLimit) : '',
  )
  const [memoryMb, setMemoryMb] = useState(
    sandbox?.memoryMb ? sandbox.memoryMb.toString() : '',
  )
  const [diskMb, setDiskMb] = useState(
    sandbox?.diskMb ? sandbox.diskMb.toString() : '',
  )
  const [timeoutSeconds, setTimeoutSeconds] = useState(
    sandbox?.timeoutSeconds ? String(sandbox.timeoutSeconds) : '',
  )
  const [networkMode, setNetworkMode] = useState(
    sandbox?.networkMode || 'whitelist',
  )
  const [allowedHosts, setAllowedHosts] = useState(
    (sandbox?.allowedHosts ?? []).join('\n'),
  )
  const [gitRepoUrl, setGitRepoUrl] = useState(sandbox?.gitRepoUrl ?? '')
  const [gitBranch, setGitBranch] = useState(sandbox?.gitBranch ?? '')
  const [sshEnabled, setSshEnabled] = useState(sandbox?.sshEnabled ?? false)
  const [confirmOpen, setConfirmOpen] = useState(false)

  // Re-seed when the underlying agent record changes (e.g. read-model
  // refetch after a successful save). Without this the staged fields keep
  // their pre-save snapshot and look "dirty" forever.
  useEffect(() => {
    setMode(sandbox?.linkedSessionId ? 'existing' : 'new')
    setLinkedSessionId(sandbox?.linkedSessionId ?? '')
    setImage(sandbox?.image ?? '')
    setCpuLimit(sandbox?.cpuLimit ? String(sandbox.cpuLimit) : '')
    setMemoryMb(sandbox?.memoryMb ? sandbox.memoryMb.toString() : '')
    setDiskMb(sandbox?.diskMb ? sandbox.diskMb.toString() : '')
    setTimeoutSeconds(
      sandbox?.timeoutSeconds ? String(sandbox.timeoutSeconds) : '',
    )
    setNetworkMode(sandbox?.networkMode || 'whitelist')
    setAllowedHosts((sandbox?.allowedHosts ?? []).join('\n'))
    setGitRepoUrl(sandbox?.gitRepoUrl ?? '')
    setGitBranch(sandbox?.gitBranch ?? '')
    setSshEnabled(sandbox?.sshEnabled ?? false)
  }, [
    sandbox?.linkedSessionId,
    sandbox?.image,
    sandbox?.cpuLimit,
    sandbox?.memoryMb,
    sandbox?.diskMb,
    sandbox?.timeoutSeconds,
    sandbox?.networkMode,
    sandbox?.allowedHosts,
    sandbox?.gitRepoUrl,
    sandbox?.gitBranch,
    sandbox?.sshEnabled,
  ])

  const parsedAllowedHosts = useMemo(
    () =>
      allowedHosts
        .split(/[\n,]/)
        .map((h) => h.trim())
        .filter(Boolean),
    [allowedHosts],
  )

  const dirty = useMemo(() => {
    if (mode !== initialMode) return true
    if (mode === 'existing') {
      return linkedSessionId !== (sandbox?.linkedSessionId ?? '')
    }
    return (
      image !== (sandbox?.image ?? '') ||
      cpuLimit !== (sandbox?.cpuLimit ? String(sandbox.cpuLimit) : '') ||
      memoryMb !== (sandbox?.memoryMb ? sandbox.memoryMb.toString() : '') ||
      diskMb !== (sandbox?.diskMb ? sandbox.diskMb.toString() : '') ||
      timeoutSeconds !==
        (sandbox?.timeoutSeconds ? String(sandbox.timeoutSeconds) : '') ||
      networkMode !== (sandbox?.networkMode || 'whitelist') ||
      parsedAllowedHosts.join(',') !==
        (sandbox?.allowedHosts ?? []).join(',') ||
      gitRepoUrl !== (sandbox?.gitRepoUrl ?? '') ||
      gitBranch !== (sandbox?.gitBranch ?? '') ||
      sshEnabled !== (sandbox?.sshEnabled ?? false)
    )
  }, [
    mode,
    initialMode,
    linkedSessionId,
    image,
    cpuLimit,
    memoryMb,
    diskMb,
    timeoutSeconds,
    networkMode,
    parsedAllowedHosts,
    gitRepoUrl,
    gitBranch,
    sshEnabled,
    sandbox,
  ])

  const handleConfirm = async () => {
    setConfirmOpen(false)
    const params: Parameters<typeof updateMutation.mutateAsync>[0] =
      mode === 'existing' && linkedSessionId
        ? { id: agent.id, sandboxConfig: { linkedSessionId } }
        : {
            id: agent.id,
            sandboxConfig: {
              image: image.trim() || undefined,
              cpuLimit: parseNumber(cpuLimit),
              memoryMb: parseNumber(memoryMb),
              diskMb: parseNumber(diskMb),
              timeoutSeconds: parseNumber(timeoutSeconds),
              networkMode,
              allowedHosts:
                networkMode === 'whitelist' && parsedAllowedHosts.length > 0
                  ? parsedAllowedHosts
                  : [],
              gitRepoUrl: gitRepoUrl.trim() || undefined,
              gitBranch: gitBranch.trim() || undefined,
              sshEnabled,
            },
          }

    try {
      await updateMutation.mutateAsync(params)
      toast.success(
        'Sandbox config saved — the runtime will restart the sandbox if infra fields changed.',
      )
    } catch (error) {
      toast.error(
        error instanceof Error
          ? `Failed to update sandbox config: ${error.message}`
          : 'Failed to update sandbox config',
      )
    }
  }

  return (
    <SettingsScroll>
      <PanelHeader
        title="Environment"
        description="Edit the sandbox shape, source binding, and egress posture inline. Changes are staged until you click Apply & restart."
      />
      <div className="grid gap-3 lg:grid-cols-2">
        <PanelCard
          title="Sandbox status"
          description="Live persistent runtime"
        >
          <div className="flex items-center gap-2">
            <Badge
              variant="outline"
              className="border-brand-main-600 bg-brand-main-800/70 text-brand-main-100"
            >
              {agent.sandboxId ? agent.sandboxId : 'No sandbox id'}
            </Badge>
            {agent.lifecycleStatus != null && (
              <LifecycleStatusBadge status={agent.lifecycleStatus} />
            )}
          </div>
          <SummaryList
            rows={[
              ['Lifecycle', lifecycleStatusLabel(agent.lifecycleStatus)],
              ['Mode', lifecycleModeLabel(agent.lifecycleMode)],
              ['Primary session', agent.primarySessionId || 'Not assigned'],
              ['Env vars', `${envVarCount} configured`],
            ]}
          />
        </PanelCard>

        <PanelCard
          title="Sandbox source"
          description="Provision a new sandbox or share an existing one"
        >
          <div className="flex gap-1.5">
            <button
              type="button"
              onClick={() => {
                setMode('new')
                setLinkedSessionId('')
              }}
              className={modeButtonClass(mode === 'new')}
            >
              New sandbox
            </button>
            <button
              type="button"
              onClick={() => setMode('existing')}
              className={modeButtonClass(mode === 'existing')}
            >
              Use existing
            </button>
          </div>
          {mode === 'existing' ? (
            <div className="space-y-2">
              <Label className="text-xs text-white/60 light:text-black/60">Running sandbox</Label>
              <Select
                value={linkedSessionId}
                onValueChange={setLinkedSessionId}
              >
                <SelectTrigger className={selectTriggerClass}>
                  <SelectValue placeholder="Select a running sandbox…" />
                </SelectTrigger>
                <SelectContent className={selectContentClass}>
                  {(runningSandboxes?.instances ?? []).map((inst) => (
                    <SelectItem key={inst.sessionId} value={inst.sessionId}>
                      {inst.name || inst.sessionId} — {inst.image}
                    </SelectItem>
                  ))}
                  {(!runningSandboxes?.instances ||
                    runningSandboxes.instances.length === 0) && (
                    <SelectItem value="__none__" disabled>
                      No running sandboxes
                    </SelectItem>
                  )}
                </SelectContent>
              </Select>
              <p className="text-[11px] leading-relaxed text-white/40 light:text-black/40">
                The agent will share this sandbox instead of creating its own.
                Resource fields are ignored while linked.
              </p>
            </div>
          ) : (
            <p className="text-[11px] leading-relaxed text-white/40 light:text-black/40">
              The agent gets a dedicated sandbox with the resource and network
              shape you configure below.
            </p>
          )}
        </PanelCard>

        {mode ==='new' && (
          <PanelCard
            title="Resources"
            description="Configured sandbox envelope"
          >
            <div className="space-y-2">
              <Label className="text-xs text-white/60 light:text-black/60">Image</Label>
              <Input
                value={image}
                onChange={(event) => setImage(event.target.value)}
                placeholder="ghcr.io/everstacklabs/sandbox:base"
                className={inputClass}
              />
            </div>
            <FieldGrid>
              <NumberField
                label="CPU (vCPU)"
                value={cpuLimit}
                onChange={setCpuLimit}
                placeholder="1"
              />
              <NumberField
                label="Memory (MB)"
                value={memoryMb}
                onChange={setMemoryMb}
                placeholder="512"
              />
              <NumberField
                label="Disk (MB)"
                value={diskMb}
                onChange={setDiskMb}
                placeholder="1024"
              />
              <NumberField
                label="Timeout (sec)"
                value={timeoutSeconds}
                onChange={setTimeoutSeconds}
                placeholder="300"
              />
            </FieldGrid>
          </PanelCard>
        )}

        {mode ==='new' && (
          <PanelCard
            title="Source control"
            description="Optional repository pre-mounted at /repo"
          >
            <div className="space-y-2">
              <Label className="text-xs text-white/60 light:text-black/60">Repo URL</Label>
              <Input
                value={gitRepoUrl}
                onChange={(event) => setGitRepoUrl(event.target.value)}
                placeholder="https://github.com/owner/repo.git"
                className={inputClass}
              />
            </div>
            <div className="space-y-2">
              <Label className="text-xs text-white/60 light:text-black/60">Branch</Label>
              <Input
                value={gitBranch}
                onChange={(event) => setGitBranch(event.target.value)}
                placeholder="main"
                className={inputClass}
              />
            </div>
            <ToggleRow
              title="SSH access"
              description="Allow operators to SSH into the sandbox for diagnostics."
              checked={sshEnabled}
              onCheckedChange={setSshEnabled}
            />
          </PanelCard>
        )}

        {mode ==='new' && (
          <PanelCard
            title="Network"
            description="Egress mode and allowed hosts"
          >
            <div className="space-y-2">
              <Label className="text-xs text-white/60 light:text-black/60">Network mode</Label>
              <Select value={networkMode} onValueChange={setNetworkMode}>
                <SelectTrigger className={selectTriggerClass}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent className={selectContentClass}>
                  <SelectItem value="allow">
                    Allow — unrestricted egress
                  </SelectItem>
                  <SelectItem value="whitelist">
                    Whitelist — gated via DNS allowlist
                  </SelectItem>
                  <SelectItem value="deny">Deny — no outbound</SelectItem>
                </SelectContent>
              </Select>
            </div>
            {networkMode ==='whitelist' && (
              <div className="space-y-2">
                <Label className="text-xs text-white/60 light:text-black/60">Allowed hosts</Label>
                <Textarea
                  value={allowedHosts}
                  onChange={(event) => setAllowedHosts(event.target.value)}
                  placeholder={'registry.npmjs.org\n*.pypi.org\ngithub.com'
                  }
                  rows={5}
                  className={`${inputClass} font-mono text-xs`}
                />
                <p className="text-[11px] leading-relaxed text-white/40 light:text-black/40">
                  One host per line. Wildcards like <code>*.example.com</code>{' '}
                  are matched at the DNS proxy.
                </p>
              </div>
            )}
          </PanelCard>
        )}
      </div>

      <div
        className={`${panelClass} mt-3 flex flex-wrap items-center justify-between gap-3 p-3`}
      >
        <div className="flex items-start gap-2">
          <AlertTriangle className="mt-0.5 size-4 shrink-0 text-warning/80" />
          <div>
            <p className="text-sm font-medium text-white light:text-brand-main-50">
              Changes restart the sandbox
            </p>
            <p className="mt-1 text-xs text-white/50 light:text-black/50">
              Applying a new resource shape, network mode, repo binding, or
              source toggle recreates the sandbox. In-flight session work may
              be interrupted. Environment variables are still managed in the
              full Edit panel.
            </p>
          </div>
        </div>
        <div className="flex items-center gap-2">
          <Button
            type="button"
            variant="outline"
            size="sm"
            onClick={onEdit}
            className={brandActionButtonClass}
          >
            <Pencil className="size-3.5" />
            Env vars & advanced
          </Button>
          <Button
            type="button"
            size="sm"
            disabled={
              !dirty ||
              updateMutation.isPending ||
              (mode ==='existing' && !linkedSessionId)
            }
            onClick={() => setConfirmOpen(true)}
            className={brandPrimaryButtonClass}
          >
            {updateMutation.isPending && (
              <Loader2 className="size-3.5 animate-spin" />
            )}
            Apply & restart
          </Button>
        </div>
      </div>

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent className="sm:max-w-md">
          <AlertDialogHeader>
            <AlertDialogTitle>Restart the sandbox?</AlertDialogTitle>
            <AlertDialogDescription>
              Saving these changes recreates the agent's sandbox with the
              new shape. Any in-flight session work running inside the
              sandbox will be lost. Linked sandboxes are re-attached
              without restart.
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={updateMutation.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              disabled={updateMutation.isPending}
              onClick={(event) => {
                event.preventDefault()
                handleConfirm()
              }}
            >
              <RotateCcw size={14} />
              {updateMutation.isPending ? 'Applying…' : 'Apply & restart'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </SettingsScroll>
  )
}

function modeButtonClass(active: boolean) {
  return `inline-flex items-center gap-1.5 rounded-md border px-3 py-1 text-xs transition-colors ${
    active
      ? 'border-brand-secondary-500 bg-brand-secondary-500/15 text-brand-secondary-400'
      : 'border-brand-main-700 bg-brand-main-900/60 text-zinc-400 light:text-zinc-600 hover:border-brand-main-500 hover:text-zinc-200 light:hover:text-zinc-800'
  }`
}

function parseNumber(value: string): number | undefined {
  const trimmed = value.trim()
  if (trimmed === '') return undefined
  const n = Number(trimmed)
  return Number.isFinite(n) && n > 0 ? n : undefined
}

function CollaborationPanel({ agent }: { agent: AgentDefinition }) {
  const { data: links = [] } = useAgentLinks(agent.id)
  const { data: agents = [] } = useAgents({
    lifecycleMode: 'persistent',
    includeHidden: true,
  })
  const createLink = useCreateAgentLink()
  const deleteLink = useDeleteAgentLink()
  const [targetId, setTargetId] = useState('')
  const candidates = agents.filter((candidate) => candidate.id !== agent.id)

  const handleCreate = async () => {
    const target = candidates.find((candidate) => candidate.id === targetId)
    if (!target) return
    try {
      await createLink.mutateAsync({
        sourceAgentId: agent.id,
        targetId: target.id,
        targetName: target.name,
        targetType: 'agent',
        linkType: AgentLinkType.PEER,
      })
      setTargetId('')
      toast.success('Agent link created')
    } catch (error) {
      toast.error(
        error instanceof Error
          ? `Failed to create link: ${error.message}`
          : 'Failed to create link',
      )
    }
  }

  return (
    <SettingsScroll>
      <PanelHeader
        title="Collaboration"
        description="Manage the live agent graph for messaging, delegation, and shared work."
      />
      <div className="grid gap-3 lg:grid-cols-[minmax(0,0.9fr)_minmax(0,1.1fr)]">
        <PanelCard
          title="Add peer link"
          description="Connect this agent to another persistent agent."
        >
          <div className="space-y-2">
            <Label className="text-xs text-white/60 light:text-black/60">Target agent</Label>
            <Select value={targetId} onValueChange={setTargetId}>
              <SelectTrigger className={selectTriggerClass}>
                <SelectValue placeholder="Select an agent" />
              </SelectTrigger>
              <SelectContent className={selectContentClass}>
                {candidates.length === 0 ? (
                  <SelectItem value="_none" disabled>
                    No other persistent agents
                  </SelectItem>
                ) : (
                  candidates.map((candidate) => (
                    <SelectItem key={candidate.id} value={candidate.id}>
                      {candidate.name}
                    </SelectItem>
                  ))
                )}
              </SelectContent>
            </Select>
          </div>
          <Button
            type="button"
            size="sm"
            disabled={!targetId || createLink.isPending}
            onClick={handleCreate}
            className={brandPrimaryButtonClass}
          >
            {createLink.isPending ? 'Linking...' : 'Create peer link'}
          </Button>
        </PanelCard>

        <PanelCard
          title="Linked agents"
          description="Existing connections available to the runtime."
        >
          {links.length === 0 ? (
            <EmptyState label="No linked agents yet." />
          ) : (
            <div className="space-y-2">
              {links.map((link) => (
                <LinkedAgentRow
                  key={link.id}
                  link={link}
                  onDelete={() => deleteLink.mutate(link.id)}
                  isDeleting={deleteLink.isPending}
                />
              ))}
            </div>
          )}
        </PanelCard>
      </div>
    </SettingsScroll>
  )
}

function GovernancePanel({ agent }: { agent: AgentDefinition }) {
  const disabledRuntimeTools = Array.isArray(
    cloneConfig(agent.config).disabled_runtime_tools,
  )
    ? (cloneConfig(agent.config).disabled_runtime_tools as unknown[]).filter(
        isString,
      )
    : []
  const hasSandboxTools =
    agent.tools?.some((tool) =>
      ['shell', 'sandbox', 'browser', 'file_write', 'apply_patch'].some(
        (risk) => tool.includes(risk),
      ),
    ) ?? false

  return (
    <SettingsScroll>
      <PanelHeader
        title="Governance"
        description="A readable control posture for approvals, risky capabilities, and audit-facing defaults."
      />
      <div className="grid gap-3 lg:grid-cols-3">
        <PostureCard
          title="Approval posture"
          value={permissionLabel(agent.taskPermissionMode)}
          tone={
            agent.taskPermissionMode === TaskPermissionMode.ALWAYS
              ? 'warn'
              : agent.taskPermissionMode === TaskPermissionMode.DENY
                ? 'muted'
                : 'good'
          }
          description="Configured through Runtime Policy."
        />
        <PostureCard
          title="Tool risk"
          value={hasSandboxTools ? 'High-capability tools' : 'Limited tools'}
          tone={hasSandboxTools ? 'warn' : 'good'}
          description={`${agent.tools?.length ?? 0} basic tools enabled.`}
        />
        <PostureCard
          title="Runtime overrides"
          value={
            disabledRuntimeTools.length
              ? `${disabledRuntimeTools.length} disabled`
              : 'No overrides'
          }
          tone={disabledRuntimeTools.length ? 'good' : 'muted'}
          description="Platform-injected tools can be restricted separately."
        />
      </div>
      <PanelCard
        title="Policy notes"
        description="Settings summarizes current posture; advanced policy engines can be layered in later."
        className="mt-3"
      >
        <div className="grid gap-2 md:grid-cols-2">
          <CheckItem label="Basic identity edits stay in the Edit panel or Identity workspace." />
          <CheckItem label="Approval posture is saved through the existing execution policy fields." />
          <CheckItem label="Dangerous destructive actions require confirmation in this UI." />
          <CheckItem label="Audit and trace inspection links remain in dedicated observability surfaces." />
        </div>
      </PanelCard>
    </SettingsScroll>
  )
}

function DiagnosticsPanel({ agent }: { agent: AgentDefinition }) {
  const { data: capabilities } = useAgentCapabilities()
  const { data: sessions = [] } = useSessions({ agentId: agent.id, limit: 5 })
  const config = cloneConfig(agent.config)
  const promptPreview = buildEffectivePromptPreview(agent)

  return (
    <SettingsScroll>
      <PanelHeader
        title="Diagnostics"
        description="Inspect what the runtime will see without turning Settings into a basic edit form."
      />
      <div className="grid gap-3 lg:grid-cols-[minmax(0,1.15fr)_minmax(0,0.85fr)]">
        <PanelCard
          title="Effective prompt preview"
          description="System prompt plus persistent identity files."
        >
          <pre className="max-h-[360px] overflow-auto whitespace-pre-wrap rounded border border-brand-main-600 bg-brand-main-950/70 p-3 text-xs leading-relaxed text-brand-main-100 scrollbar-macos">
            {promptPreview || 'No prompt or identity content configured.'}
          </pre>
        </PanelCard>
        <div className="space-y-3">
          <PanelCard title="Capability summary">
            <SummaryList
              rows={[
                ['Model', agent.model || 'Not configured'],
                ['Tools', String(agent.tools?.length ?? 0)],
                [
                  'Web search available',
                  capabilities?.web_search_available ? 'Yes' : 'No',
                ],
                ['Config keys', String(Object.keys(config).length)],
              ]}
            />
          </PanelCard>
          <PanelCard title="Recent sessions">
            {sessions.length === 0 ? (
              <EmptyState label="No recent sessions found." />
            ) : (
              <div className="space-y-2">
                {sessions.slice(0, 5).map((session) => (
                  <div
                    key={session.id}
                    className="rounded border border-brand-main-600 bg-brand-main-900/50 px-3 py-2"
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="truncate font-mono text-[11px] text-white/70 light:text-black/70">
                        {session.id}
                      </span>
                      <Badge
                        variant="outline"
                        className="border-brand-main-600 text-[10px] text-white/55 light:text-black/55"
                      >
                        {sessionStatusLabel(session.status)}
                      </Badge>
                    </div>
                    <p className="mt-1 text-[11px] text-white/40 light:text-black/40">
                      {session.turnCount} turns
                    </p>
                  </div>
                ))}
              </div>
            )}
          </PanelCard>
        </div>
      </div>
    </SettingsScroll>
  )
}

function DangerZonePanel({ agent }: { agent: AgentDefinition }) {
  const navigate = Route.useNavigate()
  const updateMutation = useUpdateAgent()
  const deleteMutation = useDeleteAgent()
  const { data: memories = [] } = useAgentMemories(agent.id, {
    activeOnly: true,
    limit: 50,
  })
  const deactivateMemory = useDeactivateAgentMemory()

  const handleToggleEnabled = async () => {
    const nextEnabled = !agent.enabled
    const confirmed = window.confirm(
      `${nextEnabled ? 'Enable' : 'Disable'} ${agent.name}?`,
    )
    if (!confirmed) return
    try {
      await updateMutation.mutateAsync({
        id: agent.id,
        tools: agent.tools ?? [],
        enabled: nextEnabled,
      })
      toast.success(nextEnabled ? 'Agent enabled' : 'Agent disabled')
    } catch (error) {
      toast.error(
        error instanceof Error
          ? `Failed to update agent: ${error.message}`
          : 'Failed to update agent',
      )
    }
  }

  const handleClearMemory = async () => {
    if (memories.length === 0) return
    const confirmed = window.confirm(
      `Deactivate ${memories.length} active memory entries for ${agent.name}?`,
    )
    if (!confirmed) return
    try {
      await Promise.all(
        memories.map((memory) =>
          deactivateMemory.mutateAsync({ memoryId: memory.id }),
        ),
      )
      toast.success('Active memories deactivated')
    } catch (error) {
      toast.error(
        error instanceof Error
          ? `Failed to clear memory: ${error.message}`
          : 'Failed to clear memory',
      )
    }
  }

  const handleDelete = async () => {
    const confirmed = window.confirm(
      `Delete ${agent.name}? This cannot be undone.`,
    )
    if (!confirmed) return
    try {
      await deleteMutation.mutateAsync(agent.id)
      toast.success('Agent deleted')
      navigate({ to: '/deployments/agents' })
    } catch (error) {
      toast.error(
        error instanceof Error
          ? `Failed to delete agent: ${error.message}`
          : 'Failed to delete agent',
      )
    }
  }

  return (
    <SettingsScroll>
      <PanelHeader
        title="Danger Zone"
        description="Destructive actions that affect the live agent or its retained context."
      />
      <div className="space-y-3">
        <DangerAction
          title={agent.enabled ? 'Disable agent' : 'Enable agent'}
          description={
            agent.enabled
              ? 'Stop new invocations without deleting configuration or history.'
              : 'Allow the agent to receive new invocations again.'
          }
          action={agent.enabled ? 'Disable' : 'Enable'}
          onClick={handleToggleEnabled}
          isPending={updateMutation.isPending}
        />
        <DangerAction
          title="Deactivate active memory"
          description="Soft-clear active memory entries while preserving the Memory tab audit trail."
          action="Deactivate active"
          onClick={handleClearMemory}
          isPending={deactivateMemory.isPending}
          disabled={memories.length === 0}
        />
        <DangerAction
          title="Delete agent"
          description="Remove this agent definition. Existing sessions may remain as historical records."
          action="Delete"
          onClick={handleDelete}
          isPending={deleteMutation.isPending}
          destructive
        />
      </div>
    </SettingsScroll>
  )
}

function PanelHeader({
  title,
  description,
}: {
  title: string
  description: string
}) {
  return (
    <div className="mb-3 shrink-0 rounded border border-brand-main-600 bg-brand-main-900/50 px-4 py-3">
      <h1 className="text-base font-semibold text-white light:text-brand-main-50">{title}</h1>
      <p className="mt-1 max-w-3xl text-xs leading-relaxed text-white/50 light:text-black/50">
        {description}
      </p>
    </div>
  )
}

function SettingsScroll({ children }: { children: ReactNode }) {
  return (
    <div>{children}</div>
  )
}

function PanelCard({
  title,
  description,
  children,
  className = '',
}: {
  title: string
  description?: string
  children?: ReactNode
  className?: string
}) {
  return (
    <section className={`${panelClass} p-4 ${className}`}>
      <div className="mb-3">
        <h2 className="text-sm font-medium text-white light:text-brand-main-50">{title}</h2>
        {description && (
          <p className="mt-1 text-xs leading-relaxed text-white/50 light:text-black/50">
            {description}
          </p>
        )}
      </div>
      <div className="space-y-3">{children}</div>
    </section>
  )
}

function FieldGrid({ children }: { children: ReactNode }) {
  return <div className="grid gap-3 sm:grid-cols-2">{children}</div>
}

function NumberField({
  label,
  value,
  onChange,
  placeholder,
}: {
  label: string
  value: string
  onChange: (value: string) => void
  placeholder: string
}) {
  return (
    <div className="space-y-2">
      <Label className="text-xs text-white/60 light:text-black/60">{label}</Label>
      <Input
        type="number"
        min={0}
        value={value}
        onChange={(event) => onChange(event.target.value)}
        placeholder={placeholder}
        className={inputClass}
      />
    </div>
  )
}

function ToggleRow({
  title,
  description,
  checked,
  onCheckedChange,
}: {
  title: string
  description: string
  checked: boolean
  onCheckedChange: (checked: boolean) => void
}) {
  return (
    <div className="flex items-start justify-between gap-4 rounded border border-brand-main-600 bg-brand-main-900/50 px-3 py-2.5">
      <div>
        <p className="text-sm text-white/80 light:text-black/80">{title}</p>
        <p className="mt-1 text-[11px] leading-relaxed text-white/40 light:text-black/40">
          {description}
        </p>
      </div>
      <Switch checked={checked} onCheckedChange={onCheckedChange} />
    </div>
  )
}

function SaveBar({
  label,
  isSaving,
  onSave,
}: {
  label: string
  isSaving: boolean
  onSave: () => void
}) {
  return (
    <div className="sticky bottom-0 mt-4 rounded border border-brand-main-600 bg-brand-main-900/95 px-4 py-3 backdrop-blur">
      <div className="flex justify-end">
        <Button
          type="button"
          size="sm"
          onClick={onSave}
          disabled={isSaving}
          className={brandPrimaryButtonClass}
        >
          {isSaving && <Loader2 className="size-3.5 animate-spin" />}
          {label}
        </Button>
      </div>
    </div>
  )
}

function SummaryList({ rows }: { rows: [string, string][] }) {
  return (
    <dl className="divide-y divide-brand-main-700/50 rounded border border-brand-main-600 bg-brand-main-900/50">
      {rows.map(([label, value]) => (
        <div
          key={label}
          className="grid grid-cols-[132px_minmax(0,1fr)] gap-3 px-3 py-2"
        >
          <dt className="text-[11px] text-white/40 light:text-black/40">{label}</dt>
          <dd className="min-w-0 truncate text-xs text-white/70 light:text-black/70">{value}</dd>
        </div>
      ))}
    </dl>
  )
}

function PostureCard({
  title,
  value,
  tone,
  description,
}: {
  title: string
  value: string
  tone: 'good' | 'warn' | 'muted'
  description: string
}) {
  const toneClass =
    tone === 'good'
      ? 'border-success-border bg-success-surface text-success'
      : tone === 'warn'
        ? 'border-warning-border bg-warning-surface text-warning'
        : 'border-brand-main-600 bg-brand-main-900/60 text-white/60 light:text-black/60'
  return (
    <div className={`${panelClass} p-4`}>
      <p className="text-xs text-white/50 light:text-black/50">{title}</p>
      <div className={`mt-3 rounded border px-3 py-2 text-sm ${toneClass}`}>
        {value}
      </div>
      <p className="mt-3 text-[11px] leading-relaxed text-white/40 light:text-black/40">
        {description}
      </p>
    </div>
  )
}

function CheckItem({ label }: { label: string }) {
  return (
    <div className="flex items-start gap-2 rounded border border-brand-main-600 bg-brand-main-900/50 px-3 py-2">
      <CheckCircle2 className="mt-0.5 size-3.5 shrink-0 text-success/80" />
      <span className="text-xs leading-relaxed text-white/60 light:text-black/60">{label}</span>
    </div>
  )
}

function LinkedAgentRow({
  link,
  onDelete,
  isDeleting,
}: {
  link: AgentLink
  onDelete: () => void
  isDeleting: boolean
}) {
  return (
    <div className="flex items-center justify-between gap-3 rounded border border-brand-main-600 bg-brand-main-900/50 px-3 py-2.5">
      <div className="min-w-0">
        <p className="truncate text-sm text-white/80 light:text-black/80">
          {link.targetName || link.targetId}
        </p>
        <p className="mt-1 flex items-center gap-2 text-[11px] text-white/35 light:text-black/35">
          <span>{linkTypeLabel(link.linkType)}</span>
          <span>/</span>
          <span>{linkProtocolLabel(link.protocol)}</span>
        </p>
      </div>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        disabled={isDeleting}
        onClick={onDelete}
        className="h-8 px-2 text-white/45 light:text-black/45 hover:text-danger"
      >
        <Trash2 className="size-3.5" />
      </Button>
    </div>
  )
}

function DangerAction({
  title,
  description,
  action,
  onClick,
  isPending,
  disabled,
  destructive,
}: {
  title: string
  description: string
  action: string
  onClick: () => void
  isPending: boolean
  disabled?: boolean
  destructive?: boolean
}) {
  return (
    <div
      className={`${panelClass} flex items-center justify-between gap-4 p-4`}
    >
      <div>
        <h2 className="text-sm font-medium text-white light:text-brand-main-50">{title}</h2>
        <p className="mt-1 text-xs leading-relaxed text-white/50 light:text-black/50">
          {description}
        </p>
      </div>
      <Button
        type="button"
        size="sm"
        variant={destructive ? 'destructive' : 'outline'}
        disabled={disabled || isPending}
        onClick={onClick}
        className={
          destructive
            ? brandPrimaryButtonClass
            : `${brandActionButtonClass} shrink-0`
        }
      >
        {destructive && <Trash2 className="size-3.5" />}
        {isPending ? 'Working...' : action}
      </Button>
    </div>
  )
}

function EmptyState({ label }: { label: string }) {
  return (
    <div className="rounded border border-dashed border-brand-main-600 bg-brand-main-900/40 px-3 py-6 text-center text-xs text-white/40 light:text-black/40">
      {label}
    </div>
  )
}

function cloneConfig(config: unknown): AgentConfig {
  if (!config || typeof config !== 'object') return {}
  return JSON.parse(JSON.stringify(config)) as AgentConfig
}

function parseOptionalInt(value: string): number | undefined {
  if (!value.trim()) return undefined
  const parsed = Number(value)
  if (!Number.isFinite(parsed)) return undefined
  return Math.max(0, Math.trunc(parsed))
}

function taskPermissionEnumToValue(mode: TaskPermissionMode | undefined) {
  if (mode === TaskPermissionMode.ALWAYS) return 'always'
  if (mode === TaskPermissionMode.DENY) return 'deny'
  return 'ask'
}

function taskPermissionValueToEnum(value: string): TaskPermissionMode {
  if (value === 'always') return TaskPermissionMode.ALWAYS
  if (value === 'deny') return TaskPermissionMode.DENY
  return TaskPermissionMode.ASK
}

function permissionLabel(mode: TaskPermissionMode | undefined) {
  if (mode === TaskPermissionMode.ALWAYS) return 'Always allow'
  if (mode === TaskPermissionMode.DENY) return 'Always deny'
  return 'Ask first'
}

function lifecycleModeLabel(mode: AgentLifecycleMode | undefined) {
  if (mode === AgentLifecycleMode.PERSISTENT) return 'Persistent'
  if (mode === AgentLifecycleMode.EPHEMERAL) return 'Ephemeral'
  return 'Unspecified'
}

function lifecycleStatusLabel(status: AgentLifecycleStatus | undefined) {
  if (status === AgentLifecycleStatus.CREATED) return 'Created'
  if (status === AgentLifecycleStatus.PROVISIONING) return 'Provisioning'
  if (status === AgentLifecycleStatus.RUNNING) return 'Running'
  if (status === AgentLifecycleStatus.IDLE) return 'Idle'
  if (status === AgentLifecycleStatus.SLEEPING) return 'Sleeping'
  if (status === AgentLifecycleStatus.WAKING) return 'Waking'
  if (status === AgentLifecycleStatus.FAILED) return 'Failed'
  if (status === AgentLifecycleStatus.TERMINATED) return 'Terminated'
  return 'Unknown'
}

function linkTypeLabel(type: AgentLinkType | undefined) {
  if (type === AgentLinkType.SUPERVISOR) return 'Supervisor'
  if (type === AgentLinkType.SUBORDINATE) return 'Subordinate'
  if (type === AgentLinkType.COLLABORATOR) return 'Collaborator'
  return 'Peer'
}

function linkProtocolLabel(protocol: number | undefined) {
  if (protocol === 2) return 'Channel'
  if (protocol === 3) return 'Webhook'
  return 'Internal'
}

function sessionStatusLabel(status: number | undefined) {
  if (status === 1) return 'Created'
  if (status === 2) return 'Running'
  if (status === 3) return 'Waiting input'
  if (status === 4) return 'Waiting approval'
  if (status === 5) return 'Completed'
  if (status === 6) return 'Failed'
  if (status === 7) return 'Cancelled'
  return 'Unknown'
}

function buildEffectivePromptPreview(agent: AgentDefinition) {
  const parts = [
    agent.systemPrompt ? `# System Prompt\n${agent.systemPrompt}` : '',
    agent.identity?.soulMd ? `# SOUL.md\n${agent.identity.soulMd}` : '',
    agent.identity?.identityMd
      ? `# IDENTITY.md\n${agent.identity.identityMd}`
      : '',
    agent.identity?.userMd ? `# USER.md\n${agent.identity.userMd}` : '',
    agent.identity?.roleMd ? `# ROLE.md\n${agent.identity.roleMd}` : '',
  ]
  return parts.filter(Boolean).join('\n\n')
}

function isString(value: unknown): value is string {
  return typeof value === 'string'
}
