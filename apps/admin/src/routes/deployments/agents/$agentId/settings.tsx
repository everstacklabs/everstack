import { ListEmpty } from '@/components/layout/shell/list-empty'
import { createFileRoute, Link } from '@tanstack/react-router'
import { z } from 'zod'
import { useEffect, useMemo, useState, type ReactNode } from 'react'
import { Bot, RotateCcw, Trash2, MessagesSquare } from 'lucide-react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import {
  AgentLifecycleMode,
  AgentLifecycleStatus,
  AgentLinkType,
  TaskPermissionMode,
  type AgentDefinition,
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
import { agentState } from '@/components/deployments/agents/agent-list'
import { StateWord } from '@/components/deployments/sandbox/status-line'
import {
  CARD,
  SETTINGS_LINK,
  SettingsCard,
  SettingsNote,
  SettingsRow,
  SettingsSelect,
  friendlyTime,
} from '@/components/deployments/sandbox/settings-rows'
import { ConsoleConfirm } from '@/components/deployments/sandbox/console-panel'
import { BranchPicker, RepositoryPicker } from '@/components/github/repository-field'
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
  Button,
  Input,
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

/** The cards in page order, for the loading state. */
const SECTION_TITLES: { id: SettingsSection; title: string; wide?: boolean }[] = [
  { id: 'identity', title: 'Identity', wide: true },
  { id: 'runtime', title: 'Runtime policy' },
  { id: 'memory', title: 'Memory policy' },
  { id: 'environment', title: 'Environment' },
  { id: 'collaboration', title: 'Collaboration' },
  { id: 'governance', title: 'Governance' },
  { id: 'diagnostics', title: 'Diagnostics' },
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
        <div className="grid min-w-0 grid-cols-1 gap-7 xl:grid-cols-2">
          <RuntimeCard agent={agent} canEdit={canEdit} />
          <MemoryCard agent={agent} canEdit={canEdit} />
          <EnvironmentCards agent={agent} canEdit={canEdit} onEdit={() => setEditOpen(true)} />
          <CollaborationCard agent={agent} canEdit={canEdit} />
          <GovernanceCard agent={agent} />
          <DiagnosticsCards agent={agent} />
          <DangerCard agent={agent} />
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
        <div className={`${CARD} p-4`}>
          <SkelRows bare count={1} lead="tile" label="Loading agent" />
        </div>
        <div className="grid min-w-0 grid-cols-1 gap-7 xl:grid-cols-2">
          {SECTION_TITLES.map((item) => (
            <div key={item.id} className={item.wide ? 'xl:col-span-2' : undefined}>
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
    <section aria-label="Summary" className={`${CARD} flex flex-wrap items-center gap-x-4 gap-y-3 p-4 max-sm:items-start`}>
      <span className="grid size-10 shrink-0 place-items-center rounded-lg bg-[var(--es-control-bg)] text-brand-main-300">
        <Bot className="size-4" aria-hidden="true" />
      </span>
      <div className="min-w-0 flex-[1_1_12rem] wrap-anywhere">
        <p className="truncate text-[15px] max-sm:whitespace-normal font-medium text-brand-main-50" {...replayMask}>{agent.name}</p>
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

// The sandbox shape is staged across four cards (Environment, Resources,
// Source control, Network) and applied together from the Environment
// card, because applying recreates the sandbox.
function EnvironmentCards({
  agent,
  canEdit,
  onEdit,
}: {
  agent: AgentDefinition
  canEdit: boolean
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
  // The connected GitHub installation the repository is cloned through; 0 for a public clone.
  const savedInstallationId = Number(sandbox?.gitInstallationId ?? 0)
  const [gitInstallationId, setGitInstallationId] = useState(savedInstallationId)
  const [sshEnabled, setSshEnabled] = useState(sandbox?.sshEnabled ?? false)
  const [confirmOpen, setConfirmOpen] = useState(false)

  // A string, so a refetch that returns the same hosts in a new array
  // doesn't wipe staged edits.
  const savedHostsKey = (sandbox?.allowedHosts ?? []).join('\n')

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
    setAllowedHosts(savedHostsKey)
    setGitRepoUrl(sandbox?.gitRepoUrl ?? '')
    setGitBranch(sandbox?.gitBranch ?? '')
    setGitInstallationId(savedInstallationId)
    setSshEnabled(sandbox?.sshEnabled ?? false)
  }, [
    sandbox?.linkedSessionId,
    sandbox?.image,
    sandbox?.cpuLimit,
    sandbox?.memoryMb,
    sandbox?.diskMb,
    sandbox?.timeoutSeconds,
    sandbox?.networkMode,
    savedHostsKey,
    sandbox?.gitRepoUrl,
    sandbox?.gitBranch,
    savedInstallationId,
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
      gitInstallationId !== savedInstallationId ||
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
    gitInstallationId,
    savedInstallationId,
    sshEnabled,
    sandbox,
  ])

  const handleConfirm = async () => {
    setConfirmOpen(false)
    const repoChanged = gitRepoUrl.trim() !== (sandbox?.gitRepoUrl ?? '')
    const branchChanged = gitBranch.trim() !== (sandbox?.gitBranch ?? '')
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
              // Sent only when changed: left out keeps the saved value, and an
              // empty repository removes it with its branch and installation.
              gitRepoUrl: repoChanged ? gitRepoUrl.trim() : undefined,
              gitBranch: repoChanged || branchChanged ? gitBranch.trim() : undefined,
              // 0 clears a saved installation (a typed public address).
              gitInstallationId: gitRepoUrl.trim() ? gitInstallationId : undefined,
              sshEnabled,
            },
          }

    try {
      await updateMutation.mutateAsync(params)
      toast.success(
        'Sandbox config saved. The runtime restarts the sandbox if its shape changed.',
      )
    } catch (error) {
      toast.error(
        error instanceof Error
          ? `Failed to update sandbox config: ${error.message}`
          : 'Failed to update sandbox config',
      )
    }
  }

  const savedShape = [
    sandbox?.cpuLimit ? `${sandbox.cpuLimit} vCPU` : null,
    sandbox?.memoryMb ? `${sandbox.memoryMb.toString()} MB memory` : null,
    sandbox?.diskMb ? `${sandbox.diskMb.toString()} MB disk` : null,
    sandbox?.timeoutSeconds ? `${sandbox.timeoutSeconds}s timeout` : null,
  ].filter(Boolean)
  const savedNetwork = sandbox?.networkMode || 'whitelist'
  const savedHosts = sandbox?.allowedHosts?.length ?? 0
  const instances = runningSandboxes?.instances ?? []

  return (
    <>
      <SettingsCard
        id="environment"
        title="Environment"
        info="Where the agent runs. Changes to the source, resources, repository or network wait until you apply them, and applying recreates the sandbox."
        action={canEdit && (
          <>
            <Button type="button" size="sm" variant="outline" onClick={onEdit}>
              Env vars and advanced
            </Button>
            <Button
              type="button"
              size="sm"
              disabled={!dirty || updateMutation.isPending || (mode === 'existing' && !linkedSessionId)}
              onClick={() => setConfirmOpen(true)}
            >
              {updateMutation.isPending ? 'Applying…' : 'Apply and restart'}
            </Button>
          </>
        )}
        headline={agent.sandboxId ? <span className="font-mono text-[14px]" {...replayMask}>{agent.sandboxId}</span> : 'No sandbox yet'}
        sub={`${lifecycleStatusLabel(agent.lifecycleStatus)} · ${lifecycleModeLabel(agent.lifecycleMode)} · ${envVarCount} env ${envVarCount === 1 ? 'var' : 'vars'}${dirty ? ' · changes waiting, apply and restart to use them' : ''}`}
      >
        <SettingsRow label="Primary session">
          {agent.primarySessionId
            ? <span className="break-all font-mono text-xs text-brand-main-100" {...replayMask}>{agent.primarySessionId}</span>
            : <span className="text-[13px] text-brand-main-50">Not assigned</span>}
        </SettingsRow>
        <SettingsRow
          label="Sandbox source"
          detail={mode === 'existing'
            ? 'Shares a running sandbox instead of creating its own. Resource fields are ignored while linked.'
            : 'A dedicated sandbox with the resources and network below.'}
        >
          <SettingsSelect
            label="Sandbox source"
            value={mode}
            options={SOURCE_OPTIONS}
            onChange={(next) => {
              setMode(next)
              if (next === 'new') setLinkedSessionId('')
            }}
            disabled={!canEdit}
            title={canEdit ? undefined : 'Your role can view these settings but not change them.'}
          />
        </SettingsRow>
        {mode === 'existing' && (
          <SettingsRow label="Running sandbox">
            <Select value={linkedSessionId} onValueChange={setLinkedSessionId} disabled={!canEdit}>
              <SelectTrigger aria-label="Running sandbox" title={canEdit ? undefined : 'Your role can view these settings but not change them.'} className="h-8 w-64 text-xs">
                <SelectValue placeholder="Select a running sandbox" />
              </SelectTrigger>
              <SelectContent>
                {instances.map((inst) => (
                  <SelectItem key={inst.sessionId} value={inst.sessionId} className="text-xs">
                    <span {...replayMask}>{inst.name || inst.sessionId} · {inst.image}</span>
                  </SelectItem>
                ))}
                {instances.length === 0 && (
                  <SelectItem value="__none__" disabled className="text-xs">
                    No running sandboxes
                  </SelectItem>
                )}
              </SelectContent>
            </Select>
          </SettingsRow>
        )}
        <SettingsNote>
          Applying recreates the sandbox, so work running inside it may be interrupted. A linked sandbox is attached without a restart.
        </SettingsNote>
      </SettingsCard>

      {mode === 'new' && (
        <SettingsCard
          id="agent-resources"
          title="Resources"
          headline={<span className="font-mono text-[14px]" {...replayMask}>{sandbox?.image || 'Default image'}</span>}
          sub={savedShape.length > 0 ? savedShape.join(' · ') : 'Default size'}
        >
          <SettingsRow label="Image" labelFor="agent-sandbox-image">
            <RowInput id="agent-sandbox-image" value={image} onChange={setImage} placeholder="ghcr.io/everstacklabs/sandbox:base" canEdit={canEdit} mono wide />
          </SettingsRow>
          <SettingsRow label="CPU (vCPU)" labelFor="agent-sandbox-cpu">
            <RowInput id="agent-sandbox-cpu" type="number" value={cpuLimit} onChange={setCpuLimit} placeholder="1" canEdit={canEdit} />
          </SettingsRow>
          <SettingsRow label="Memory (MB)" labelFor="agent-sandbox-memory">
            <RowInput id="agent-sandbox-memory" type="number" value={memoryMb} onChange={setMemoryMb} placeholder="512" canEdit={canEdit} />
          </SettingsRow>
          <SettingsRow label="Disk (MB)" labelFor="agent-sandbox-disk">
            <RowInput id="agent-sandbox-disk" type="number" value={diskMb} onChange={setDiskMb} placeholder="1024" canEdit={canEdit} />
          </SettingsRow>
          <SettingsRow label="Timeout (seconds)" labelFor="agent-sandbox-timeout">
            <RowInput id="agent-sandbox-timeout" type="number" value={timeoutSeconds} onChange={setTimeoutSeconds} placeholder="300" canEdit={canEdit} />
          </SettingsRow>
        </SettingsCard>
      )}

      {mode === 'new' && (
        <SettingsCard
          id="agent-source-control"
          title="Source control"
          headline={sandbox?.gitRepoUrl
            ? <span className="break-all font-mono text-[14px]" {...replayMask}>{sandbox.gitRepoUrl}</span>
            : 'No repository'}
          sub={sandbox?.gitRepoUrl ? `Mounted at /repo${sandbox.gitBranch ? `, branch ${sandbox.gitBranch}` : ''}${savedInstallationId > 0 ? ', cloned through the connected GitHub account' : ''}` : 'A repository set here is mounted at /repo.'}
        >
          <SettingsRow label="Repository">
            <div className="w-64 max-w-full">
              <RepositoryPicker
                value={gitRepoUrl}
                installationId={gitInstallationId}
                disabled={!canEdit}
                onChange={(repo) => {
                  setGitRepoUrl(repo.url)
                  setGitBranch(repo.defaultBranch)
                  setGitInstallationId(repo.installationId)
                }}
                onUrlChange={(url) => {
                  setGitRepoUrl(url)
                  setGitInstallationId(0)
                }}
                onClear={() => {
                  setGitRepoUrl('')
                  setGitBranch('')
                  setGitInstallationId(0)
                }}
                urlPlaceholder="https://github.com/owner/repo"
                urlHint="A public repository, cloned without your GitHub account."
                missingAccount="Connect it in Settings, Integrations, to pick from your repositories."
              />
            </div>
          </SettingsRow>
          {gitRepoUrl.trim() && (
            <SettingsRow label="Branch">
              <div className="w-64 max-w-full">
                <BranchPicker installationId={gitInstallationId} repo={gitRepoUrl} value={gitBranch} onChange={setGitBranch} disabled={!canEdit} />
              </div>
            </SettingsRow>
          )}
          <SettingsRow label="SSH access" detail="Lets operators SSH into the sandbox to diagnose it.">
            <Switch checked={sshEnabled} onCheckedChange={setSshEnabled} disabled={!canEdit} aria-label="SSH access" title={canEdit ? undefined : 'Your role can view these settings but not change them.'} />
          </SettingsRow>
        </SettingsCard>
      )}

      {mode === 'new' && (
        <SettingsCard
          id="agent-network"
          title="Network"
          headline={NETWORK_OPTIONS.find((option) => option.value === savedNetwork)?.label ?? savedNetwork}
          sub={savedNetwork === 'whitelist' ? `${savedHosts.toLocaleString()} allowed ${savedHosts === 1 ? 'host' : 'hosts'}` : NETWORK_DETAIL[savedNetwork]}
        >
          <SettingsRow label="Outbound traffic" detail={NETWORK_DETAIL[networkMode]}>
            <SettingsSelect
              label="Outbound traffic"
              value={networkMode}
              options={NETWORK_OPTIONS}
              onChange={setNetworkMode}
              disabled={!canEdit}
              title={canEdit ? undefined : 'Your role can view these settings but not change them.'}
            />
          </SettingsRow>
          {networkMode === 'whitelist' && (
            <SettingsRow
              label="Allowed hosts"
              detail={<>One host per line. Wildcards like <code>*.example.com</code> are matched at the DNS proxy.</>}
              labelFor="agent-sandbox-hosts"
            >
              <Textarea
                id="agent-sandbox-hosts"
                value={allowedHosts}
                onChange={(event) => setAllowedHosts(event.target.value)}
                placeholder={'registry.npmjs.org\n*.pypi.org\ngithub.com'}
                rows={4}
                disabled={!canEdit}
                title={canEdit ? undefined : 'Your role can view these settings but not change them.'}
                className="w-64 font-mono text-xs"
                {...replayMask}
              />
            </SettingsRow>
          )}
        </SettingsCard>
      )}

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent className="sm:max-w-md">
          <AlertDialogHeader>
            <AlertDialogTitle>Restart the sandbox?</AlertDialogTitle>
            <AlertDialogDescription>
              Saving these changes recreates the agent's sandbox with the
              new shape. Any session work running inside it will be lost.
              A linked sandbox is attached without a restart.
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
              <RotateCcw className="size-3.5" />
              {updateMutation.isPending ? 'Applying…' : 'Apply and restart'}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

const SOURCE_OPTIONS: { value: SandboxMode; label: string }[] = [
  { value: 'new', label: 'New sandbox' },
  { value: 'existing', label: 'A running sandbox' },
]

const NETWORK_OPTIONS = [
  { value: 'allow', label: 'Allow all outbound' },
  { value: 'whitelist', label: 'Allowlist only' },
  { value: 'deny', label: 'No outbound' },
]

const NETWORK_DETAIL: Record<string, string> = {
  allow: 'Any host can be reached.',
  whitelist: 'Only the hosts listed, checked at the DNS proxy.',
  deny: 'No outbound connections.',
}

function parseNumber(value: string): number | undefined {
  const trimmed = value.trim()
  if (trimmed === '') return undefined
  const n = Number(trimmed)
  return Number.isFinite(n) && n > 0 ? n : undefined
}

function CollaborationCard({ agent, canEdit }: { agent: AgentDefinition; canEdit: boolean }) {
  const { data: links = [], isLoading: linksLoading } = useAgentLinks(agent.id)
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
    <SettingsCard
      id="collaboration"
      title="Collaboration"
      info="Linked agents can message this agent, take delegated work and share it. Only persistent agents can be linked."
      headline={linksLoading ? 'Linked agents' : links.length === 0 ? 'No linked agents' : `${links.length.toLocaleString()} linked ${links.length === 1 ? 'agent' : 'agents'}`}
    >
      {linksLoading && <SkelRows bare count={2} lines={2} lead="none" trail="icon" label="Loading linked agents" className="border-t border-[var(--es-edge)] py-3" />}
      {links.map((link) => (
        <SettingsRow
          key={link.id}
          label={<span {...replayMask}>{link.targetName || link.targetId}</span>}
          detail={`${linkTypeLabel(link.linkType)} · ${linkProtocolLabel(link.protocol)}`}
        >
          {canEdit && (
            <Button
              type="button"
              variant="ghost"
              size="icon"
              aria-label="Remove link"
              disabled={deleteLink.isPending}
              onClick={() => deleteLink.mutate(link.id)}
              className="size-8 text-brand-main-400 hover:text-danger"
            >
              <Trash2 className="size-3.5" />
            </Button>
          )}
        </SettingsRow>
      ))}
      {canEdit && (
        <SettingsRow label="Add a peer" detail="Connect this agent to another persistent agent.">
          <Select value={targetId} onValueChange={setTargetId}>
            <SelectTrigger aria-label="Agent to link" className="h-8 w-48 text-xs">
              <SelectValue placeholder="Select an agent" />
            </SelectTrigger>
            <SelectContent>
              {candidates.length === 0 ? (
                <SelectItem value="_none" disabled className="text-xs">
                  No other persistent agents
                </SelectItem>
              ) : (
                candidates.map((candidate) => (
                  <SelectItem key={candidate.id} value={candidate.id} className="text-xs">
                    <span {...replayMask}>{candidate.name}</span>
                  </SelectItem>
                ))
              )}
            </SelectContent>
          </Select>
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={!targetId || createLink.isPending}
            onClick={handleCreate}
          >
            {createLink.isPending ? 'Linking…' : 'Link'}
          </Button>
        </SettingsRow>
      )}
    </SettingsCard>
  )
}

/** A read-only value on the right of a settings row. */
function Value({ children }: { children: ReactNode }) {
  return <span className="text-[13px] text-brand-main-50">{children}</span>
}

function GovernanceCard({ agent }: { agent: AgentDefinition }) {
  const disabledRuntimeTools = disabledRuntimeToolsOf(agent)
  const toolCount = agent.tools?.length ?? 0
  const hasSandboxTools =
    agent.tools?.some((tool) =>
      ['shell', 'sandbox', 'browser', 'file_write', 'apply_patch'].some(
        (risk) => tool.includes(risk),
      ),
    ) ?? false

  return (
    <SettingsCard
      id="governance"
      title="Governance"
      info="A summary of the current posture. Basic identity edits stay in Edit basic details or the Identity card, approval posture saves through Runtime policy, destructive actions ask first, and audit and traces live in Observability."
      headline={permissionLabel(agent.taskPermissionMode)}
      sub="Approval posture, set in Runtime policy."
    >
      <SettingsRow label="Approval posture"><Value>{permissionLabel(agent.taskPermissionMode)}</Value></SettingsRow>
      <SettingsRow label="Tool risk" detail={`${toolCount.toLocaleString()} basic ${toolCount === 1 ? 'tool' : 'tools'} enabled`}>
        <Value>{hasSandboxTools ? 'High-capability tools' : 'Limited tools'}</Value>
      </SettingsRow>
      <SettingsRow
        label="Runtime overrides"
        detail={disabledRuntimeTools.length > 0
          ? <span {...replayMask}>{disabledRuntimeTools.join(', ')}</span>
          : 'Tools the platform adds can be turned off in Runtime policy.'}
      >
        <Value>{disabledRuntimeTools.length > 0 ? `${disabledRuntimeTools.length.toLocaleString()} disabled` : 'No overrides'}</Value>
      </SettingsRow>
    </SettingsCard>
  )
}

function DiagnosticsCards({ agent }: { agent: AgentDefinition }) {
  const { data: capabilities } = useAgentCapabilities()
  const { data: sessions = [], isLoading: sessionsLoading } = useSessions({ agentId: agent.id, limit: 5 })
  const config = cloneConfig(agent.config)
  const promptPreview = buildEffectivePromptPreview(agent)
  const promptLines = promptPreview ? promptPreview.split('\n').filter(Boolean).length : 0
  const recent = sessions.slice(0, 5)

  return (
    <>
      <SettingsCard
        id="diagnostics"
        title="Diagnostics"
        info="What the runtime sees for this agent, from its saved settings."
        headline={<span className="font-mono text-[14px]">{agent.model || 'No model set'}</span>}
        sub={`${(agent.tools?.length ?? 0).toLocaleString()} tools · ${Object.keys(config).length.toLocaleString()} config keys`}
      >
        <SettingsRow label="Web search available">
          <Value>{capabilities?.web_search_available ? 'Yes' : 'No'}</Value>
        </SettingsRow>
        <div className="border-t border-[var(--es-edge)] pt-3 pb-1 text-xs text-brand-main-400">Recent sessions</div>
        {sessionsLoading && <SkelRows bare count={2} lines={2} lead="none" trail="text" label="Loading recent sessions" className="pb-3" />}
        {!sessionsLoading && recent.length === 0 && <ListEmpty compact icon={MessagesSquare} title="No sessions">
          Start a conversation to see the agent’s sessions here.
        </ListEmpty>}
        {recent.map((session) => (
          <SettingsRow
            key={session.id}
            label={<span className="font-mono text-xs" {...replayMask}>{session.id}</span>}
            detail={`${session.turnCount.toLocaleString()} ${session.turnCount === 1 ? 'turn' : 'turns'}`}
          >
            <span className="text-xs text-brand-main-400">{sessionStatusLabel(session.status)}</span>
          </SettingsRow>
        ))}
      </SettingsCard>

      <SettingsCard
        id="agent-effective-prompt"
        title="Effective prompt"
        info="The system prompt followed by the identity files, as the runtime assembles them."
        headline={promptPreview ? `${promptLines.toLocaleString()} ${promptLines === 1 ? 'line' : 'lines'}` : 'No prompt or identity content'}
        sub={promptPreview ? undefined : "The agent runs on the model's defaults and the context each run passes in."}
      >
        {promptPreview && (
          <pre
            className="max-h-[360px] overflow-y-auto whitespace-pre-wrap break-words border-t border-[var(--es-edge)] py-3 font-mono text-xs leading-relaxed text-brand-main-100 scrollbar-macos"
            {...replayMask}
          >
            {promptPreview}
          </pre>
        )}
      </SettingsCard>
    </>
  )
}

type DangerQuestion = 'toggle' | 'memory' | 'delete'

function DangerCard({ agent }: { agent: AgentDefinition }) {
  const navigate = Route.useNavigate()
  const { can } = usePermissions()
  const canEdit = can('resource:edit')
  const canDelete = can('resource:delete')
  const updateMutation = useUpdateAgent()
  const deleteMutation = useDeleteAgent()
  const { data: memories = [] } = useAgentMemories(agent.id, {
    activeOnly: true,
    limit: 50,
  })
  const deactivateMemory = useDeactivateAgentMemory()
  const [question, setQuestion] = useState<DangerQuestion | null>(null)

  if (!canEdit && !canDelete) return null

  const handleToggleEnabled = async () => {
    const nextEnabled = !agent.enabled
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
    } finally {
      setQuestion(null)
    }
  }

  const handleClearMemory = async () => {
    if (memories.length === 0) return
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
    } finally {
      setQuestion(null)
    }
  }

  const handleDelete = async () => {
    try {
      await deleteMutation.mutateAsync(agent.id)
      toast.success('Agent deleted')
      setQuestion(null)
      navigate({ to: '/deployments/agents' })
    } catch (error) {
      setQuestion(null)
      toast.error(
        error instanceof Error
          ? `Failed to delete agent: ${error.message}`
          : 'Failed to delete agent',
      )
    }
  }

  const confirm = {
    toggle: {
      title: agent.enabled ? 'Disable this agent?' : 'Enable this agent?',
      description: agent.enabled
        ? 'It stops taking new invocations. Its configuration and history are kept.'
        : 'It starts taking new invocations again.',
      confirmLabel: agent.enabled ? 'Disable' : 'Enable',
      pending: updateMutation.isPending,
      onConfirm: handleToggleEnabled,
    },
    memory: {
      title: 'Deactivate active memory?',
      description: `${memories.length.toLocaleString()} active ${memories.length === 1 ? 'entry stops' : 'entries stop'} being recalled. The Memory tab keeps the record.`,
      confirmLabel: 'Deactivate',
      pending: deactivateMemory.isPending,
      onConfirm: handleClearMemory,
    },
    delete: {
      title: 'Delete this agent?',
      description: "This can't be undone. Existing sessions may remain as historical records.",
      confirmLabel: 'Delete agent',
      pending: deleteMutation.isPending,
      onConfirm: handleDelete,
    },
  }[question ?? 'toggle']

  return (
    <SettingsCard id="danger" title="Danger zone">
      {canEdit && (
        <SettingsRow
          label={agent.enabled ? 'Disable agent' : 'Enable agent'}
          detail={agent.enabled
            ? 'Stops new invocations without deleting configuration or history.'
            : 'Lets the agent take new invocations again.'}
        >
          <Button type="button" size="sm" variant="outline" disabled={updateMutation.isPending} onClick={() => setQuestion('toggle')}>
            {agent.enabled ? 'Disable' : 'Enable'}
          </Button>
        </SettingsRow>
      )}
      {canEdit && (
        <SettingsRow label="Deactivate active memory" detail="Soft-clears active entries; the Memory tab keeps the record.">
          <Button
            type="button"
            size="sm"
            variant="outline"
            disabled={memories.length === 0 || deactivateMemory.isPending}
            onClick={() => setQuestion('memory')}
          >
            {deactivateMemory.isPending ? 'Clearing…' : 'Deactivate'}
          </Button>
        </SettingsRow>
      )}
      {canDelete && (
        <SettingsRow label="Delete agent" detail="Removes this agent definition. Existing sessions may remain as historical records.">
          <Button type="button" size="sm" variant="outline" className="text-danger" disabled={deleteMutation.isPending} onClick={() => setQuestion('delete')}>
            Delete
          </Button>
        </SettingsRow>
      )}
      <ConsoleConfirm
        open={question !== null}
        title={confirm.title}
        description={confirm.description}
        confirmLabel={confirm.confirmLabel}
        pending={confirm.pending}
        onCancel={() => setQuestion(null)}
        onConfirm={() => void confirm.onConfirm()}
      />
    </SettingsCard>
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
