import { ListEmpty } from '@/components/layout/shell/list-empty'
import { Segmented, SlidingTabsList, SlidingTabsTrigger } from '@everstack/ui/rows'
import { useState, useMemo, useEffect, useCallback, useRef } from 'react'
import {
  X,
  ChevronUp,
  ChevronDown,
  Search,
  ChevronRight,
  Loader2,
  BookOpen,
  Sparkles,
  Trash2,
  Plug,
  FolderGit2,
  SearchX,
  Unplug,
} from 'lucide-react'
import { ui } from '@everstack/ui'
import { Code, ConnectError } from '@everstack/client'
import { toast } from '@everstack/ui/components'
import {
  useCreateAgent,
  useUpdateAgent,
  useAgents,
  useAgentLinks,
  useCreateAgentLink,
  useDeleteAgentLink,
} from '@/hooks/deployments/use-agents'
import { useFunctions } from '@/hooks/deployments/use-functions'
import { useFederatedTools, useMcpServers } from '@/hooks/gateway/use-mcp'
import { mcpToolName, WORKFLOW_RUNTIME_TOOLS } from './tool-catalog'
import type { McpToolEntry } from './tools-tab-content'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import {
  useGitHubInstallations,
  useGitHubRepositories,
  useGitHubBranches,
} from '@/hooks/integrations/use-github'
import { useCollections } from '@/hooks/deployments/use-memory'
import {
  AgentMode,
  TaskPermissionMode,
  AgentLifecycleMode,
  AgentLinkType,
  type AgentDefinition,
} from '@/server/agents'
import {
  useSandboxTemplates,
  useSandboxInstances,
} from '@/hooks/deployments/use-sandbox'
import type { SandboxTemplate } from '@/server/sandbox'
import { useRuntimeConfigSection } from '@/hooks/gateway/use-runtime-config'
import { useLicenseStatus } from '@/hooks/license/use-license-status'
import {
  SANDBOX_MACHINE_PROFILES,
  estimateDiskHourlyUsd,
  resolveSandboxPricing,
  sandboxMachineProfilesForTier,
} from '@/lib/sandbox-pricing'
import { Iconify } from '@everstack/ui/icons'
import { PlanLimitNotice } from '@/components/billing/plan-limit-notice'
import { isPlanLimitError } from '@/lib/plan-limit-error'
import { getApiBaseUrl } from '@/lib/api-url'
import { getCloudBillingUrl, isCloudManaged } from '@/lib/cloud-mode'
import { ConfigureProviderSheet } from '@/components/providers'
import { ToolsTabContent } from './tools-tab-content'
import { McpTabContent } from './mcp-tab-content'

const {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetBody,
  Button,
  Input,
  Label,
  Textarea,
  Switch,
  Select,
  SelectTrigger,
  SelectValue,
  SelectContent,
  SelectItem,
  SelectGroup,
  SelectLabel,
  Tabs,
  TabsContent,

  Popover,
  PopoverTrigger,
  PopoverContent,
} = ui

const brandSelectTriggerClass =
  'w-full bg-brand-main-900/60 border-brand-main-600 text-zinc-200'
const brandSelectContentClass =
  'bg-brand-main-900 border-brand-main-600 text-zinc-200'
const brandInputClass = 'bg-brand-main-900 border-brand-main-600'
const brandTextareaClass =
  'bg-brand-main-900 border-brand-main-600 focus-visible:border-brand-main-300 focus-visible:ring-[var(--es-focus)] focus-visible:ring-[1px]'
const DEFAULT_MAX_STEPS = ''
const DEFAULT_WORKING_DIRECTORY = '/workspace'
const DEFAULT_AGENT_COLOR = '#64748b'

const AGENT_COLORS = [
  { hex: '#64748b', label: 'Slate' },
  { hex: '#6b7280', label: 'Gray' },
  { hex: '#ef4444', label: 'Red' },
  { hex: '#f97316', label: 'Orange' },
  { hex: '#eab308', label: 'Yellow' },
  { hex: '#22c55e', label: 'Green' },
  { hex: '#14b8a6', label: 'Teal' },
  { hex: '#3b82f6', label: 'Blue' },
  { hex: '#6366f1', label: 'Indigo' },
  { hex: '#a855f7', label: 'Purple' },
  { hex: '#ec4899', label: 'Pink' },
  { hex: '#f43f5e', label: 'Rose' },
] as const

// ─── Sandbox templates (fallback when API unavailable) ─────────────
const FALLBACK_TEMPLATES: SandboxTemplate[] = [
  {
    id: 'tpl_node',
    name: 'Node.js',
    slug: 'node',
    description: 'JavaScript/TypeScript runtime',
    icon: 'simple-icons:nodedotjs',
    iconColor: '#5FA04E',
    image: 'ghcr.io/everstacklabs/sandbox:node',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'whitelist',
    workDir: '/workspace',
  },
  {
    id: 'tpl_deno',
    name: 'Deno',
    slug: 'deno',
    description: 'Secure TypeScript runtime',
    icon: 'simple-icons:deno',
    iconColor: '#70FFAF',
    image: 'ghcr.io/everstacklabs/sandbox:deno',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'whitelist',
    workDir: '/workspace',
  },
  {
    id: 'tpl_python',
    name: 'Python',
    slug: 'python',
    description: 'Python 3 with pip',
    icon: 'simple-icons:python',
    iconColor: '#3776AB',
    image: 'ghcr.io/everstacklabs/sandbox:python',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'whitelist',
    workDir: '/workspace',
  },
  {
    id: 'tpl_rust',
    name: 'Rust',
    slug: 'rust',
    description: 'Rust with cargo',
    icon: 'simple-icons:rust',
    iconColor: '#DEA584',
    image: 'ghcr.io/everstacklabs/sandbox:rust',
    cpuLimit: 2,
    memoryMb: 1024,
    diskMb: 2048,
    timeoutSeconds: 600,
    networkMode: 'whitelist',
    workDir: '/workspace',
  },
  {
    id: 'tpl_go',
    name: 'Go',
    slug: 'go',
    description: 'Go with modules',
    icon: 'simple-icons:go',
    iconColor: '#00ADD8',
    image: 'ghcr.io/everstacklabs/sandbox:go',
    cpuLimit: 2,
    memoryMb: 1024,
    diskMb: 2048,
    timeoutSeconds: 600,
    networkMode: 'whitelist',
    workDir: '/workspace',
  },
  {
    id: 'tpl_ubuntu',
    name: 'Ubuntu',
    slug: 'ubuntu',
    description: 'General-purpose Linux with Node.js and Python',
    icon: 'simple-icons:ubuntu',
    iconColor: '#E95420',
    image: 'ghcr.io/everstacklabs/sandbox:fullstack',
    cpuLimit: 1,
    memoryMb: 512,
    diskMb: 1024,
    timeoutSeconds: 300,
    networkMode: 'whitelist',
    workDir: '/workspace',
  },
]

const CUSTOM_TEMPLATE_OPTION = {
  id: 'custom',
  name: 'Custom',
  slug: 'custom',
  description: 'Use any Docker image',
  icon: 'heroicons:cube-transparent',
  iconColor: 'var(--color-brand-main-200)',
  image: '',
} as const

// ─── Machine profiles ──────────────────────────────────────────────
const DEFAULT_MACHINE_PROFILE = SANDBOX_MACHINE_PROFILES[0]!

function matchMachineProfile(
  cpu: number,
  memoryMb: number,
  diskMb: number,
): string {
  const match = SANDBOX_MACHINE_PROFILES.find(
    (p) => p.cpu === cpu && p.memoryMb === memoryMb && p.diskMb === diskMb,
  )
  return match?.id ?? 'custom'
}

function matchTemplateSlug(
  image: string,
  templates: SandboxTemplate[],
): string {
  if (!image) return 'custom'
  const match = templates.find((t) => t.image === image)
  return match?.slug ?? 'custom'
}

// Server errors the user can act on carry a message worth showing; anything
// else (internal, unavailable) falls back to the generic text so backend
// details never reach the toast.
const USER_ACTIONABLE_CODES = new Set<Code>([
  Code.InvalidArgument,
  Code.FailedPrecondition,
  Code.ResourceExhausted,
  Code.PermissionDenied,
  Code.NotFound,
])

function agentSaveErrorMessage(
  err: unknown,
  action: 'create' | 'update',
  name: string,
): string {
  const fallback = `Failed to ${action} agent`
  const connectErr = ConnectError.from(err)
  if (connectErr.code === Code.AlreadyExists) {
    return `An agent named "${name.trim()}" already exists. Choose a different name.`
  }
  if (USER_ACTIONABLE_CODES.has(connectErr.code) && connectErr.rawMessage) {
    return `${fallback}: ${connectErr.rawMessage}`
  }
  return fallback
}

function formatCost(amount: number): string {
  const decimals = Math.abs(amount) >= 1 ? 2 : 4
  return new Intl.NumberFormat('en-US', {
    style: 'currency',
    currency: 'USD',
    minimumFractionDigits: decimals,
    maximumFractionDigits: decimals,
  }).format(amount)
}

type AgentModeValue = 'primary' | 'subagent'
type TaskPermissionValue = 'ask' | 'always' | 'deny'

interface InstalledSkill {
  name: string
  description: string
  source: string
  content: string
  installed_at: string
}

interface RegistrySkill {
  source: string
  skillId: string
  name: string
  installs: number
}

type RegistryView = 'all-time' | 'trending' | 'hot'

const REGISTRY_VIEWS: { key: RegistryView; label: string }[] = [
  { key: 'all-time', label: 'All Time' },
  { key: 'trending', label: 'Trending' },
  { key: 'hot', label: 'Hot' },
]

function registryInstallSpec(skill: RegistrySkill): string {
  const repoName = skill.source.split('/').pop()
  if (repoName === skill.skillId) return skill.source
  return `${skill.source}/${skill.skillId}`
}

function formatInstalls(n: number): string {
  if (n >= 1_000_000) return `${(n / 1_000_000).toFixed(1)}M`
  if (n >= 1_000) return `${(n / 1_000).toFixed(1)}k`
  return String(n)
}

function parseExistingSkillsConfig(
  agent?: AgentDefinition | null,
): InstalledSkill[] {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const skills = cfg?.skills
    if (!Array.isArray(skills)) return []
    return skills.filter(
      (s: any) => s && typeof s.content === 'string' && s.content.length > 0,
    ) as InstalledSkill[]
  } catch {
    return []
  }
}

function parseExistingDisabledRuntimeTools(
  agent?: AgentDefinition | null,
): string[] {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const tools = cfg?.disabled_runtime_tools
    if (!Array.isArray(tools)) return []
    return tools.filter((tool): tool is string => typeof tool === 'string')
  } catch {
    return []
  }
}

function predictRuntimeToolNames(options: {
  sandboxEnabled: boolean
  browserEnabled: boolean
  memoryEnabled: boolean
  spawnEnabled: boolean
  forkEnabled: boolean
  hasRepo: boolean
  hasSkills: boolean
}) {
  const names = new Set<string>([...WORKFLOW_RUNTIME_TOOLS, 'ask_user'])

  if (options.sandboxEnabled) {
    ;[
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
    ].forEach((name) => names.add(name))
  }

  if (options.sandboxEnabled && options.browserEnabled) {
    ;[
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
    ].forEach((name) => names.add(name))
  }

  if (options.memoryEnabled) {
    ;['memory_store', 'memory_query'].forEach((name) => names.add(name))
  }

  if (options.spawnEnabled) {
    ;['spawn_agent', 'parallel_tasks', 'check_job'].forEach((name) =>
      names.add(name),
    )
  }

  if (options.forkEnabled) names.add('fork')
  if (options.hasRepo) {
    ;['repo_glob', 'repo_read_file'].forEach((name) => names.add(name))
  }
  if (options.hasSkills) names.add('use_skill')

  return Array.from(names)
}

interface AgentFormProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  agent?: AgentDefinition | null
  activeTab?: string
  onActiveTabChange?: (tab: string) => void
}

function parseExistingSpawnConfig(agent?: AgentDefinition | null) {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const spawn = cfg?.spawn as Record<string, any> | undefined
    if (!spawn)
      return {
        enabled: false,
        maxDepth: 3,
        maxTotalSpawns: 10,
        childTimeout: 120,
        tokenBudget: 100000,
        planningMode: 'off' as string,
        plannerModel: 'gpt-4o-mini' as string,
      }
    return {
      enabled: spawn.enabled === true,
      maxDepth: typeof spawn.maxDepth === 'number' ? spawn.maxDepth : 3,
      maxTotalSpawns:
        typeof spawn.maxTotalSpawns === 'number' ? spawn.maxTotalSpawns : 10,
      childTimeout:
        typeof spawn.childTimeout === 'number' ? spawn.childTimeout : 120,
      tokenBudget:
        typeof spawn.totalTokenBudget === 'number'
          ? spawn.totalTokenBudget
          : 100000,
      planningMode:
        typeof spawn.planning_mode === 'string' ? spawn.planning_mode : 'off',
      plannerModel:
        typeof spawn.planner_model === 'string'
          ? spawn.planner_model
          : 'gpt-4o-mini',
    }
  } catch {
    return {
      enabled: false,
      maxDepth: 3,
      maxTotalSpawns: 10,
      childTimeout: 120,
      tokenBudget: 100000,
      planningMode: 'off' as string,
      plannerModel: 'gpt-4o-mini' as string,
    }
  }
}

function parseExistingSpawnAsync(agent?: AgentDefinition | null) {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const spawn = cfg?.spawn as Record<string, any> | undefined
    return spawn?.async === true
  } catch {
    return false
  }
}

function parseExistingForkConfig(agent?: AgentDefinition | null) {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const fork = cfg?.fork as Record<string, any> | undefined
    if (!fork) return { enabled: false, maxConcurrent: 3, timeout: 120 }
    return {
      enabled: fork.enabled === true,
      maxConcurrent:
        typeof fork.max_concurrent === 'number' ? fork.max_concurrent : 3,
      timeout: typeof fork.timeout === 'number' ? fork.timeout : 120,
    }
  } catch {
    return { enabled: false, maxConcurrent: 3, timeout: 120 }
  }
}

function parseExistingMonitorConfig(agent?: AgentDefinition | null) {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const mon = cfg?.monitor as Record<string, any> | undefined
    if (!mon)
      return {
        enabled: false,
        maxContextTokens: 128000,
        summarizationModel: 'gpt-4o-mini',
      }
    return {
      enabled: mon.enabled === true,
      maxContextTokens:
        typeof mon.max_context_tokens === 'number'
          ? mon.max_context_tokens
          : 128000,
      summarizationModel:
        typeof mon.summarization_model === 'string'
          ? mon.summarization_model
          : 'gpt-4o-mini',
    }
  } catch {
    return {
      enabled: false,
      maxContextTokens: 128000,
      summarizationModel: 'gpt-4o-mini',
    }
  }
}

function parseExistingDigestConfig(agent?: AgentDefinition | null) {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const digest = cfg?.digest as Record<string, any> | undefined
    if (!digest)
      return {
        enabled: false,
        refreshInterval: 3600,
        digestModel: 'gpt-4o-mini',
        maxBulletinSize: 4000,
      }
    return {
      enabled: digest.enabled === true,
      refreshInterval:
        typeof digest.refresh_interval === 'number'
          ? digest.refresh_interval
          : 3600,
      digestModel:
        typeof digest.digest_model === 'string'
          ? digest.digest_model
          : 'gpt-4o-mini',
      maxBulletinSize:
        typeof digest.max_bulletin_size === 'number'
          ? digest.max_bulletin_size
          : 4000,
    }
  } catch {
    return {
      enabled: false,
      refreshInterval: 3600,
      digestModel: 'gpt-4o-mini',
      maxBulletinSize: 4000,
    }
  }
}

function parseExistingMemoryConfig(agent?: AgentDefinition | null) {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const mem = cfg?.memory as Record<string, any> | undefined
    if (!mem) {
      return {
        enabled: false,
        scope: 'agent',
        autoRetrieve: true,
        autoExtract: true,
        topK: 10,
        collections: [] as string[],
      }
    }
    const rawCollections = mem.collections
    const collections = Array.isArray(rawCollections)
      ? rawCollections.filter((c: any) => typeof c === 'string')
      : []
    return {
      enabled: mem.enabled === true,
      scope: String(mem.scope ?? mem.scope ?? 'agent'),
      autoRetrieve: mem.auto_retrieve !== false && mem.autoRetrieve !== false,
      autoExtract: mem.auto_extract !== false && mem.autoExtract !== false,
      topK: Number(mem.auto_retrieve_top_k ?? mem.autoRetrieveTopK ?? 10),
      collections: collections as string[],
    }
  } catch {
    return {
      enabled: false,
      scope: 'agent',
      autoRetrieve: true,
      autoExtract: true,
      topK: 10,
      collections: [] as string[],
    }
  }
}

function parseExistingSandboxConfig(agent?: AgentDefinition | null) {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const sb = cfg?.sandbox as Record<string, any> | undefined
    if (!sb) {
      // Default new agents to unrestricted egress. The previous default
      // ('whitelist' with allowed_hosts=[]) was a footgun: the DNS proxy
      // correctly enforces the policy and NXDOMAINs every lookup, but
      // users read the symptom as "the sandbox has no internet" and we
      // burned cycles debugging plumbing that was working perfectly.
      // `allow` matches the "VM I can install packages in" mental model;
      // operators can opt into whitelist + curate the list when they
      // need it.
      return {
        enabled: false,
        image: '',
        cpuLimit: DEFAULT_MACHINE_PROFILE.cpu,
        memoryMb: DEFAULT_MACHINE_PROFILE.memoryMb,
        diskMb: DEFAULT_MACHINE_PROFILE.diskMb,
        timeoutSeconds: 300,
        networkMode: 'allow',
        allowedHosts: [] as string[],
        gitRepoUrl: '',
        gitBranch: '',
        gitInstallationId: 0,
        persistent: false,
        linkedSessionId: '',
      }
    }

    const cpuLimit = Number(sb.cpu_limit ?? sb.cpuLimit)
    const memoryMb = Number(sb.memory_mb ?? sb.memoryMb)
    const diskMb = Number(sb.disk_mb ?? sb.diskMb)
    const timeoutSeconds = Number(sb.timeout_seconds ?? sb.timeoutSeconds)
    const gitInstallationId = Number(
      sb.git_installation_id ?? sb.gitInstallationId,
    )

    return {
      enabled: sb.enabled === true,
      image: typeof sb.image === 'string' ? sb.image : '',
      cpuLimit:
        Number.isFinite(cpuLimit) && cpuLimit > 0
          ? cpuLimit
          : DEFAULT_MACHINE_PROFILE.cpu,
      memoryMb:
        Number.isFinite(memoryMb) && memoryMb > 0
          ? memoryMb
          : DEFAULT_MACHINE_PROFILE.memoryMb,
      diskMb:
        Number.isFinite(diskMb) && diskMb > 0
          ? diskMb
          : DEFAULT_MACHINE_PROFILE.diskMb,
      timeoutSeconds:
        Number.isFinite(timeoutSeconds) && timeoutSeconds > 0
          ? timeoutSeconds
          : 300,
      networkMode:
        typeof sb.network_mode === 'string'
          ? sb.network_mode
          : typeof sb.networkMode === 'string'
            ? sb.networkMode
            : 'deny',
      allowedHosts: Array.isArray(sb.allowed_hosts)
        ? sb.allowed_hosts.filter((h: any) => typeof h === 'string')
        : Array.isArray(sb.allowedHosts)
          ? sb.allowedHosts.filter((h: any) => typeof h === 'string')
          : [],
      gitRepoUrl:
        typeof sb.git_repo_url === 'string'
          ? sb.git_repo_url
          : typeof sb.gitRepoUrl === 'string'
            ? sb.gitRepoUrl
            : '',
      gitBranch:
        typeof sb.git_branch === 'string'
          ? sb.git_branch
          : typeof sb.gitBranch === 'string'
            ? sb.gitBranch
            : '',
      gitInstallationId:
        Number.isFinite(gitInstallationId) && gitInstallationId > 0
          ? Math.trunc(gitInstallationId)
          : 0,
      persistent: sb.persistent === true,
      linkedSessionId:
        typeof sb.linked_session_id === 'string'
          ? sb.linked_session_id
          : typeof sb.linkedSessionId === 'string'
            ? sb.linkedSessionId
            : '',
    }
  } catch {
    return {
      enabled: false,
      image: '',
      cpuLimit: DEFAULT_MACHINE_PROFILE.cpu,
      memoryMb: DEFAULT_MACHINE_PROFILE.memoryMb,
      diskMb: DEFAULT_MACHINE_PROFILE.diskMb,
      timeoutSeconds: 300,
      networkMode: 'deny',
      gitRepoUrl: '',
      gitBranch: '',
      gitInstallationId: 0,
      persistent: false,
      linkedSessionId: '',
    }
  }
}

function parseExistingBrowserConfig(agent?: AgentDefinition | null) {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const br = cfg?.browser as Record<string, any> | undefined
    if (!br) return { enabled: false, headless: true }
    return {
      enabled: br.enabled === true,
      headless: br.headless !== false,
    }
  } catch {
    return { enabled: false, headless: true }
  }
}

function parseExistingFallbackConfig(agent?: AgentDefinition | null) {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    const fb = cfg?.fallback as Record<string, any> | undefined
    if (!fb) return { enabled: false, models: [] as string[] }
    return {
      enabled: fb.enabled === true,
      models: Array.isArray(fb.models)
        ? fb.models.filter((m: any) => typeof m === 'string')
        : [],
    }
  } catch {
    return { enabled: false, models: [] as string[] }
  }
}

function parseExistingAPIType(agent?: AgentDefinition | null): string {
  try {
    const cfg = agent?.config as Record<string, any> | undefined
    if (cfg?.api_type === 'responses') return 'responses'
  } catch {
    /* ignore */
  }
  return 'chat_completions'
}

function modeEnumToValue(mode: AgentMode | undefined): AgentModeValue {
  if (mode === AgentMode.SUBAGENT) return 'subagent'
  return 'primary'
}

function modeValueToEnum(mode: AgentModeValue): AgentMode {
  return mode === 'subagent' ? AgentMode.SUBAGENT : AgentMode.PRIMARY
}

function taskPermissionEnumToValue(
  mode: TaskPermissionMode | undefined,
): TaskPermissionValue {
  if (mode === TaskPermissionMode.ALWAYS) return 'always'
  if (mode === TaskPermissionMode.DENY) return 'deny'
  return 'ask'
}

function taskPermissionValueToEnum(
  mode: TaskPermissionValue,
): TaskPermissionMode {
  if (mode === 'always') return TaskPermissionMode.ALWAYS
  if (mode === 'deny') return TaskPermissionMode.DENY
  return TaskPermissionMode.ASK
}

function parseExistingHidden(agent?: AgentDefinition | null): boolean {
  if (!agent) return false
  if (agent.hidden) return true
  return modeEnumToValue(agent.mode) === 'subagent'
}

function parseMaxStepsInput(agent?: AgentDefinition | null): string {
  if (!agent) return DEFAULT_MAX_STEPS
  if (
    typeof agent.maxSteps === 'number' &&
    Number.isFinite(agent.maxSteps) &&
    agent.maxSteps > 0
  ) {
    return String(agent.maxSteps)
  }
  return DEFAULT_MAX_STEPS
}

function parseGitHubRepo(
  value: string,
): { owner: string; repo: string; fullName: string } | null {
  const raw = value.trim()
  if (!raw) return null

  let normalized = raw
  const githubPrefix = 'https://github.com/'
  if (normalized.startsWith(githubPrefix)) {
    normalized = normalized.slice(githubPrefix.length)
  }
  normalized = normalized.replace(/\.git$/, '').replace(/^\/+|\/+$/g, '')

  const parts = normalized.split('/')
  if (parts.length < 2) return null
  const owner = parts[0]
  const repo = parts[1]
  if (!owner || !repo) return null

  return { owner, repo, fullName: `${owner}/${repo}` }
}

export function AgentFormDialog({
  open,
  onOpenChange,
  agent,
  activeTab: activeTabProp,
  onActiveTabChange,
}: AgentFormProps) {
  const isEditing = !!agent
  const createMutation = useCreateAgent()
  const updateMutation = useUpdateAgent()
  const { data: functions = [] } = useFunctions()
  const { data: mcpServersList = [] } = useMcpServers(true)
  const { data: federatedMcpTools = [] } = useFederatedTools()
  const mcpToolEntries = useMemo<McpToolEntry[]>(() => {
    if (!federatedMcpTools.length) return []
    const serverById = new Map(mcpServersList.map((s) => [s.id, s]))
    return federatedMcpTools.flatMap((tool) => {
      const server = serverById.get(tool.serverId)
      if (!server) return []
      return [
        {
          name: mcpToolName(server.name, tool.name),
          toolName: tool.name,
          serverId: tool.serverId,
          serverName: server.name,
          description: tool.description ?? '',
        },
      ]
    })
  }, [federatedMcpTools, mcpServersList])
  const { data: gatewayModels = [], isLoading: modelsLoading } =
    useGatewayModels()
  const {
    data: gitHubInstallations = [],
    isLoading: gitHubInstallationsLoading,
  } = useGitHubInstallations()

  // Inline provider connect sheet (shown when no models are configured)
  const [connectProviderOpen, setConnectProviderOpen] = useState(false)
  const [connectProviderName, setConnectProviderName] = useState<string | null>(
    null,
  )

  const [name, setName] = useState(agent?.name ?? '')
  const [model, setModel] = useState(agent?.model ?? '')
  const [description, setDescription] = useState(agent?.description ?? '')
  const [systemPrompt, setSystemPrompt] = useState(agent?.systemPrompt ?? '')
  const [maxTurns, setMaxTurns] = useState(agent?.maxTurns ?? 25)
  const [maxToolCallsPerTurn, setMaxToolCallsPerTurn] = useState(
    agent?.maxToolCallsPerTurn ?? 10,
  )
  const [mode, setMode] = useState<AgentModeValue>(modeEnumToValue(agent?.mode))
  const [maxStepsInput, setMaxStepsInput] = useState(parseMaxStepsInput(agent))
  const [taskPermission, setTaskPermission] = useState<TaskPermissionValue>(
    taskPermissionEnumToValue(agent?.taskPermissionMode),
  )
  const [hidden, setHidden] = useState(parseExistingHidden(agent))
  const [color, setColor] = useState(agent?.color ?? '')
  const [workingDirectory, setWorkingDirectory] = useState(
    agent?.workingDirectory ?? DEFAULT_WORKING_DIRECTORY,
  )
  const [mentionAlias, setMentionAlias] = useState(agent?.mentionAlias ?? '')
  const [enabled, setEnabled] = useState(agent?.enabled ?? true)
  const [lifecycleMode, setLifecycleMode] = useState<AgentLifecycleMode>(
    agent?.lifecycleMode === AgentLifecycleMode.PERSISTENT
      ? AgentLifecycleMode.PERSISTENT
      : AgentLifecycleMode.EPHEMERAL,
  )
  const [selectedTools, setSelectedTools] = useState<string[]>(
    agent?.tools ?? [],
  )
  const attachedMcpServerCount = useMemo(() => {
    if (!mcpServersList.length || !mcpToolEntries.length) return 0
    const selectedSet = new Set(selectedTools)
    const byServer = new Map<string, McpToolEntry[]>()
    for (const t of mcpToolEntries) {
      const list = byServer.get(t.serverId)
      if (list) list.push(t)
      else byServer.set(t.serverId, [t])
    }
    let count = 0
    for (const server of mcpServersList) {
      const tools = byServer.get(server.id) ?? []
      if (tools.length === 0) continue
      if (tools.every((t) => selectedSet.has(t.name))) count++
    }
    return count
  }, [mcpServersList, mcpToolEntries, selectedTools])
  const [apiType, setApiType] = useState(parseExistingAPIType(agent))

  const existingSpawn = parseExistingSpawnConfig(agent)
  const [spawnEnabled, setSpawnEnabled] = useState(existingSpawn.enabled)
  const [spawnMaxDepth, setSpawnMaxDepth] = useState(existingSpawn.maxDepth)
  const [spawnMaxTotalSpawns, setSpawnMaxTotalSpawns] = useState(
    existingSpawn.maxTotalSpawns,
  )
  const [spawnChildTimeout, setSpawnChildTimeout] = useState(
    existingSpawn.childTimeout,
  )
  const [spawnTokenBudget, setSpawnTokenBudget] = useState(
    existingSpawn.tokenBudget,
  )
  const [spawnPlanningMode, setSpawnPlanningMode] = useState(
    existingSpawn.planningMode,
  )
  const [spawnPlannerModel, setSpawnPlannerModel] = useState(
    existingSpawn.plannerModel,
  )
  const [spawnAsync, setSpawnAsync] = useState(parseExistingSpawnAsync(agent))

  // Fork config state
  const existingFork = parseExistingForkConfig(agent)
  const [forkEnabled, setForkEnabled] = useState(existingFork.enabled)
  const [forkMaxConcurrent, setForkMaxConcurrent] = useState(
    existingFork.maxConcurrent,
  )
  const [forkTimeout, setForkTimeout] = useState(existingFork.timeout)

  // Monitor config state
  const existingMonitor = parseExistingMonitorConfig(agent)
  const [monitorEnabled, setMonitorEnabled] = useState(existingMonitor.enabled)
  const [monitorMaxContextTokens, setMonitorMaxContextTokens] = useState(
    existingMonitor.maxContextTokens,
  )
  const [monitorSummarizationModel, setMonitorSummarizationModel] = useState(
    existingMonitor.summarizationModel,
  )

  // Digest config state
  const existingDigest = parseExistingDigestConfig(agent)
  const [digestEnabled, setDigestEnabled] = useState(existingDigest.enabled)
  const [digestRefreshInterval, setDigestRefreshInterval] = useState(
    existingDigest.refreshInterval,
  )
  const [digestModel, setDigestModel] = useState(existingDigest.digestModel)
  const [digestMaxBulletinSize, setDigestMaxBulletinSize] = useState(
    existingDigest.maxBulletinSize,
  )

  // Identity state (persistent agents only)
  const existingIdentity = (agent as any)?.identity
  const [soulMd, setSoulMd] = useState(existingIdentity?.soulMd ?? '')
  const [identityMd, setIdentityMd] = useState(
    existingIdentity?.identityMd ?? '',
  )
  const [userMd, setUserMd] = useState(existingIdentity?.userMd ?? '')
  const [roleMd, setRoleMd] = useState(existingIdentity?.roleMd ?? '')

  const existingSandbox = parseExistingSandboxConfig(agent)
  const [sandboxEnabled, setSandboxEnabled] = useState(
    agent?.lifecycleMode === AgentLifecycleMode.PERSISTENT
      ? true
      : existingSandbox.enabled,
  )
  const [sandboxImage, setSandboxImage] = useState(existingSandbox.image)
  const [sandboxCpuLimit, setSandboxCpuLimit] = useState(
    existingSandbox.cpuLimit,
  )
  const [sandboxMemoryMb, setSandboxMemoryMb] = useState(
    existingSandbox.memoryMb,
  )
  const [sandboxDiskMb, setSandboxDiskMb] = useState(existingSandbox.diskMb)
  const [sandboxTimeoutSeconds, setSandboxTimeoutSeconds] = useState(
    existingSandbox.timeoutSeconds,
  )
  const [sandboxNetworkMode, setSandboxNetworkMode] = useState(
    existingSandbox.networkMode,
  )
  const [sandboxAllowedHosts, setSandboxAllowedHosts] = useState<string[]>(
    existingSandbox.allowedHosts ?? [],
  )
  const [sandboxHostInput, setSandboxHostInput] = useState('')
  const [sandboxGitRepoUrl, setSandboxGitRepoUrl] = useState(
    existingSandbox.gitRepoUrl,
  )
  const [sandboxGitBranch, setSandboxGitBranch] = useState(
    existingSandbox.gitBranch,
  )
  const [sandboxGitInstallationId, setSandboxGitInstallationId] = useState(
    existingSandbox.gitInstallationId > 0
      ? String(existingSandbox.gitInstallationId)
      : '',
  )

  // Browser automation config
  const existingBrowser = parseExistingBrowserConfig(agent)
  const [browserEnabled, setBrowserEnabled] = useState(existingBrowser.enabled)
  const [browserHeadless, setBrowserHeadless] = useState(
    existingBrowser.headless,
  )

  // Sandbox mode: 'new' creates a fresh sandbox, 'existing' links to a running one
  const [sandboxMode, setSandboxMode] = useState<'new' | 'existing'>(
    existingSandbox.linkedSessionId ? 'existing' : 'new',
  )
  const [linkedSessionId, setLinkedSessionId] = useState(
    existingSandbox.linkedSessionId,
  )
  const RUNNING_SANDBOX_OPTS = useMemo(
    () => ({ status: 'running' as const, limit: 100 }),
    [],
  )
  const { data: runningSandboxes } = useSandboxInstances(RUNNING_SANDBOX_OPTS)

  // Sandbox template & machine profile state
  const { data: apiTemplates } = useSandboxTemplates()
  const sandboxTemplates =
    apiTemplates && apiTemplates.length > 0 ? apiTemplates : FALLBACK_TEMPLATES
  const [selectedTemplateSlug, setSelectedTemplateSlug] = useState(() =>
    matchTemplateSlug(existingSandbox.image, sandboxTemplates),
  )
  const [selectedMachineId, setSelectedMachineId] = useState(() =>
    matchMachineProfile(
      existingSandbox.cpuLimit,
      existingSandbox.memoryMb,
      existingSandbox.diskMb,
    ),
  )

  // Pricing
  const { data: licenseData } = useLicenseStatus()
  const { data: featuresSection } = useRuntimeConfigSection('features')
  const tier = licenseData?.license?.tier ?? 'free'
  const managedCloud = useMemo(() => isCloudManaged(), [])
  const sandboxBillingEnabled =
    !managedCloud || (licenseData?.license?.sandbox_billing_enabled ?? false)
  const availableMachineProfiles = useMemo(
    () =>
      managedCloud
        ? sandboxMachineProfilesForTier(tier)
        : SANDBOX_MACHINE_PROFILES,
    [managedCloud, tier],
  )
  const sandboxPricing = useMemo(
    () => resolveSandboxPricing(featuresSection?.config),
    [featuresSection?.config],
  )
  const computeCost = useMemo(() => {
    return { perHour, perDay: perHour * 24, perMonth: perHour * 24 * 30 }
  }, [sandboxCpuLimit, sandboxMemoryMb, sandboxDiskMb, sandboxPricing, tier])

  // Memory config state
  const existingMemory = parseExistingMemoryConfig(agent)
  const [memoryEnabled, setMemoryEnabled] = useState(existingMemory.enabled)
  const [memoryScope, setMemoryScope] = useState(existingMemory.scope)
  const [memoryAutoRetrieve, setMemoryAutoRetrieve] = useState(
    existingMemory.autoRetrieve,
  )
  const [memoryAutoExtract, setMemoryAutoExtract] = useState(
    existingMemory.autoExtract,
  )
  const [memoryTopK, setMemoryTopK] = useState(existingMemory.topK)
  const [memoryCollections, setMemoryCollections] = useState<string[]>(
    existingMemory.collections,
  )
  const { data: availableCollections = [] } = useCollections()

  // Skills config state
  const existingSkills = parseExistingSkillsConfig(agent)
  const [skills, setSkills] = useState<InstalledSkill[]>(existingSkills)
  const [disabledRuntimeTools, setDisabledRuntimeTools] = useState<string[]>(
    parseExistingDisabledRuntimeTools(agent),
  )
  const [skillSpecInput, setSkillSpecInput] = useState('')
  const [skillResolving, setSkillResolving] = useState(false)
  const [skillSearch, setSkillSearch] = useState('')
  const [debouncedSkillSearch, setDebouncedSkillSearch] = useState('')
  const [registryView, setRegistryView] = useState<RegistryView>('all-time')
  const [registrySkills, setRegistrySkills] = useState<RegistrySkill[]>([])
  const [registryHasMore, setRegistryHasMore] = useState(false)
  const [registryPage, setRegistryPage] = useState(0)
  const [registryLoading, setRegistryLoading] = useState(false)
  const [searchResults, setSearchResults] = useState<RegistrySkill[]>([])
  const [searchCount, setSearchCount] = useState(0)
  const [searchLoading, setSearchLoading] = useState(false)
  const [customSkillOpen, setCustomSkillOpen] = useState(false)
  const skillsScrollRef = useRef<HTMLDivElement>(null)

  // Agent links (peer communication)
  const { data: agentLinks = [] } = useAgentLinks(agent?.id ?? '')
  const PERSISTENT_AGENTS_OPTS = useMemo(
    () => ({ lifecycleMode: 'persistent' as const }),
    [],
  )
  const { data: allAgents = [] } = useAgents(PERSISTENT_AGENTS_OPTS)
  const createLinkMutation = useCreateAgentLink()
  const deleteLinkMutation = useDeleteAgentLink()
  const [peerAgentId, setPeerAgentId] = useState('')
  const [peerLinkType, setPeerLinkType] = useState<
    'peer' | 'supervisor' | 'subordinate'
  >('peer')
  const linkTypeToEnum = (t: string) => {
    if (t === 'supervisor') return AgentLinkType.SUPERVISOR
    if (t === 'subordinate') return AgentLinkType.SUBORDINATE
    return AgentLinkType.PEER
  }
  // Agents available for linking (exclude self and already-linked agents)
  const linkedTargetIds = useMemo(
    () => new Set(agentLinks.map((l) => l.targetId)),
    [agentLinks],
  )
  const availablePeerAgents = useMemo(
    () =>
      allAgents.filter((a) => a.id !== agent?.id && !linkedTargetIds.has(a.id)),
    [allAgents, agent?.id, linkedTargetIds],
  )

  const existingFallback = parseExistingFallbackConfig(agent)
  const [fallbackEnabled, setFallbackEnabled] = useState(
    existingFallback.enabled,
  )
  const [fallbackModels, setFallbackModels] = useState<string[]>(
    existingFallback.models,
  )
  const [fallbackModelToAdd, setFallbackModelToAdd] = useState('')
  const [activeTabLocal, setActiveTabLocal] = useState('basics')
  const activeTab = activeTabProp ?? activeTabLocal
  const setActiveTab = onActiveTabChange ?? setActiveTabLocal
  const [gitRepoSearch, setGitRepoSearch] = useState('')
  const runtimeToolNames = useMemo(
    () =>
      predictRuntimeToolNames({
        sandboxEnabled,
        browserEnabled,
        memoryEnabled,
        spawnEnabled,
        forkEnabled,
        hasRepo: Boolean(sandboxGitRepoUrl.trim()),
        hasSkills: skills.length > 0,
      }),
    [
      sandboxEnabled,
      browserEnabled,
      memoryEnabled,
      spawnEnabled,
      forkEnabled,
      sandboxGitRepoUrl,
      skills,
    ],
  )
  const explicitSelectedTools = useMemo(
    () => selectedTools.filter((tool) => !runtimeToolNames.includes(tool)),
    [selectedTools, runtimeToolNames],
  )
  // Determine if the selected model is from an OpenAI provider
  const isOpenAIModel = useMemo(() => {
    if (!model || gatewayModels.length === 0) return false
    const openaiGroup = gatewayModels.find((g) =>
      g.provider.toLowerCase().includes('openai'),
    )
    return openaiGroup?.models.includes(model) ?? false
  }, [model, gatewayModels])

  // Auto-reset API type when switching away from OpenAI models.
  // The Responses API is OpenAI-specific; leaving it set for non-OpenAI
  // models would route calls to OpenAI's endpoint and fail.
  useEffect(() => {
    if (!isOpenAIModel && apiType === 'responses') {
      setApiType('chat_completions')
    }
  }, [isOpenAIModel, apiType])

  // Available fallback models (exclude the primary model)
  const availableFallbackModels = useMemo(() => {
    return gatewayModels
      .map((g) => ({
        ...g,
        models: g.models.filter(
          (m) => m !== model && !fallbackModels.includes(m),
        ),
      }))
      .filter((g) => g.models.length > 0)
  }, [gatewayModels, model, fallbackModels])

  const isPending = createMutation.isPending || updateMutation.isPending
  const selectedGitInstallationId = Number(sandboxGitInstallationId)
  const parsedSandboxRepo = useMemo(
    () => parseGitHubRepo(sandboxGitRepoUrl),
    [sandboxGitRepoUrl],
  )
  const repoQueryOptions = useMemo(
    () => ({ query: gitRepoSearch || undefined, page: 1, perPage: 50 }),
    [gitRepoSearch],
  )
  const { data: gitHubReposData, isLoading: gitHubReposLoading } =
    useGitHubRepositories(
      Number.isFinite(selectedGitInstallationId)
        ? selectedGitInstallationId
        : 0,
      repoQueryOptions,
    )
  const BRANCH_OPTS = useMemo(() => ({ page: 1, perPage: 100 }), [])
  const { data: gitHubBranches = [], isLoading: gitHubBranchesLoading } =
    useGitHubBranches(
      Number.isFinite(selectedGitInstallationId)
        ? selectedGitInstallationId
        : 0,
      parsedSandboxRepo?.owner ?? '',
      parsedSandboxRepo?.repo ?? '',
      BRANCH_OPTS,
    )
  const gitHubRepos = gitHubReposData?.repositories ?? []
  const selectedRepoIsInList = useMemo(
    () =>
      !!parsedSandboxRepo &&
      gitHubRepos.some((repo) => repo.fullName === parsedSandboxRepo.fullName),
    [gitHubRepos, parsedSandboxRepo],
  )
  const selectedGitInstallationExists = useMemo(
    () =>
      gitHubInstallations.some(
        (inst) => String(inst.installationId) === sandboxGitInstallationId,
      ),
    [gitHubInstallations, sandboxGitInstallationId],
  )

  useEffect(() => {
    if (!open) return

    const spawn = parseExistingSpawnConfig(agent)
    const sb = parseExistingSandboxConfig(agent)
    const fallback = parseExistingFallbackConfig(agent)

    setName(agent?.name ?? '')
    setModel(agent?.model ?? '')
    setDescription(agent?.description ?? '')
    setSystemPrompt(agent?.systemPrompt ?? '')
    setMaxTurns(agent?.maxTurns ?? 25)
    setMaxToolCallsPerTurn(agent?.maxToolCallsPerTurn ?? 10)
    setMode(modeEnumToValue(agent?.mode))
    setMaxStepsInput(parseMaxStepsInput(agent))
    setTaskPermission(taskPermissionEnumToValue(agent?.taskPermissionMode))
    setHidden(parseExistingHidden(agent))
    setColor(agent?.color ?? '')
    setWorkingDirectory(agent?.workingDirectory ?? DEFAULT_WORKING_DIRECTORY)
    setMentionAlias(agent?.mentionAlias ?? '')
    setEnabled(agent?.enabled ?? true)
    setLifecycleMode(
      agent?.lifecycleMode === AgentLifecycleMode.PERSISTENT
        ? AgentLifecycleMode.PERSISTENT
        : AgentLifecycleMode.EPHEMERAL,
    )
    setSelectedTools(agent?.tools ?? [])
    setApiType(parseExistingAPIType(agent))

    setSpawnEnabled(spawn.enabled)
    setSpawnMaxDepth(spawn.maxDepth)
    setSpawnMaxTotalSpawns(spawn.maxTotalSpawns)
    setSpawnChildTimeout(spawn.childTimeout)
    setSpawnTokenBudget(spawn.tokenBudget)
    setSpawnPlanningMode(spawn.planningMode)
    setSpawnPlannerModel(spawn.plannerModel)
    setSpawnAsync(parseExistingSpawnAsync(agent))

    const fork = parseExistingForkConfig(agent)
    setForkEnabled(fork.enabled)
    setForkMaxConcurrent(fork.maxConcurrent)
    setForkTimeout(fork.timeout)

    const mon = parseExistingMonitorConfig(agent)
    setMonitorEnabled(mon.enabled)
    setMonitorMaxContextTokens(mon.maxContextTokens)
    setMonitorSummarizationModel(mon.summarizationModel)

    const dig = parseExistingDigestConfig(agent)
    setDigestEnabled(dig.enabled)
    setDigestRefreshInterval(dig.refreshInterval)
    setDigestModel(dig.digestModel)
    setDigestMaxBulletinSize(dig.maxBulletinSize)

    const isPersistent = agent?.lifecycleMode === AgentLifecycleMode.PERSISTENT
    setSandboxEnabled(isPersistent ? true : sb.enabled)
    setSandboxImage(sb.image)
    setSandboxCpuLimit(sb.cpuLimit)
    setSandboxMemoryMb(sb.memoryMb)
    setSandboxDiskMb(sb.diskMb)
    setSandboxTimeoutSeconds(sb.timeoutSeconds)
    setSandboxNetworkMode(sb.networkMode)
    setSandboxAllowedHosts(sb.allowedHosts ?? [])
    setSandboxHostInput('')
    setSandboxGitRepoUrl(sb.gitRepoUrl)
    setSandboxGitBranch(sb.gitBranch)
    setSandboxGitInstallationId(
      sb.gitInstallationId > 0 ? String(sb.gitInstallationId) : '',
    )
    setSelectedTemplateSlug(matchTemplateSlug(sb.image, sandboxTemplates))
    setSelectedMachineId(
      matchMachineProfile(sb.cpuLimit, sb.memoryMb, sb.diskMb),
    )

    setFallbackEnabled(fallback.enabled)
    setFallbackModels(fallback.models)
    setFallbackModelToAdd('')
    setDisabledRuntimeTools(parseExistingDisabledRuntimeTools(agent))
    setActiveTab('basics')
    setGitRepoSearch('')

    const identity = (agent as any)?.identity
    setSoulMd(identity?.soulMd ?? '')
    setIdentityMd(identity?.identityMd ?? '')
    setUserMd(identity?.userMd ?? '')
    setRoleMd(identity?.roleMd ?? '')

    setSkills(parseExistingSkillsConfig(agent))
    setSkillSpecInput('')
    setSkillSearch('')
    setDebouncedSkillSearch('')
    setRegistryView('all-time')
    setRegistrySkills([])
    setRegistryPage(0)
    setSearchResults([])
    setCustomSkillOpen(false)
  }, [open, agent?.id])

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!name || !model) {
      toast.error('Name and model are required')
      return
    }

    const createsNewSandbox = sandboxEnabled && sandboxMode === 'new'
    if (managedCloud && createsNewSandbox && selectedMachineId === 'custom') {
      toast.error('Choose one of the supported fixed sandbox sizes')
      return
    }
    if (
      managedCloud &&
      createsNewSandbox &&
      lifecycleMode === AgentLifecycleMode.PERSISTENT &&
      !sandboxBillingEnabled
    ) {
      toast.error(
        "You have used this month's included sandbox hours. Add credit to keep running.",
      )
      return
    }

    const maxStepsValue = Number(maxStepsInput)
    const maxSteps =
      Number.isFinite(maxStepsValue) && maxStepsValue > 0
        ? Math.trunc(maxStepsValue)
        : undefined
    const workingDirectoryValue = workingDirectory.trim() || undefined
    const mentionAliasValue = mentionAlias.trim() || undefined

    if (mentionAliasValue && !/^[a-z0-9_-]+$/i.test(mentionAliasValue)) {
      toast.error(
        'Mention alias may only contain letters, numbers, "-" and "_"',
      )
      return
    }

    const config: Record<string, any> = {
      ...((agent?.config as Record<string, any>) ?? {}),
    }

    // API type
    if (isOpenAIModel && apiType !== 'chat_completions') {
      config.api_type = apiType
    } else {
      delete config.api_type
    }

    // Fallback
    if (fallbackEnabled && fallbackModels.length > 0) {
      config.fallback = {
        enabled: true,
        models: fallbackModels,
        max_attempts: 1,
        backoff_ms: 100,
      }
    } else {
      delete config.fallback
    }

    if (spawnEnabled) {
      config.spawn = {
        enabled: true,
        maxDepth: spawnMaxDepth,
        maxTotalSpawns: spawnMaxTotalSpawns,
        childTimeout: spawnChildTimeout,
        totalTokenBudget: spawnTokenBudget,
        planning_mode: spawnPlanningMode,
        planner_model: spawnPlannerModel,
        async: spawnAsync,
      }
    } else {
      delete config.spawn
    }

    if (forkEnabled) {
      config.fork = {
        enabled: true,
        max_concurrent: forkMaxConcurrent,
        timeout: forkTimeout,
      }
    } else {
      delete config.fork
    }

    if (monitorEnabled) {
      config.monitor = {
        enabled: true,
        max_context_tokens: monitorMaxContextTokens,
        summarization_model: monitorSummarizationModel,
      }
    } else {
      delete config.monitor
    }

    if (digestEnabled) {
      config.digest = {
        enabled: true,
        refresh_interval: digestRefreshInterval,
        digest_model: digestModel,
        max_bulletin_size: digestMaxBulletinSize,
      }
    } else {
      delete config.digest
    }

    // Build memory config (independent of sandbox)
    if (memoryEnabled) {
      config.memory = {
        enabled: true,
        scope: memoryScope,
        auto_retrieve: memoryAutoRetrieve,
        auto_retrieve_top_k: memoryTopK,
        auto_extract: memoryAutoExtract,
        ...(memoryCollections.length > 0
          ? { collections: memoryCollections }
          : {}),
      }
    } else {
      delete config.memory
    }

    // Skills config
    if (skills.length > 0) {
      config.skills = skills
    } else {
      delete config.skills
    }

    if (sandboxEnabled) {
      if (sandboxMode === 'existing' && linkedSessionId) {
        // Link to existing sandbox — minimal config
        const existingSandboxConfig =
          config.sandbox && typeof config.sandbox === 'object'
            ? (config.sandbox as Record<string, any>)
            : {}

        config.sandbox = {
          ...existingSandboxConfig,
          enabled: true,
          linked_session_id: linkedSessionId,
          persistent: lifecycleMode === AgentLifecycleMode.PERSISTENT,
        }
        // Remove fields that don't apply when linking
        delete config.sandbox.image
        delete config.sandbox.cpu_limit
        delete config.sandbox.memory_mb
        delete config.sandbox.disk_mb
        delete config.sandbox.timeout_seconds
        delete config.sandbox.network_mode
        delete config.sandbox.allowed_hosts
        delete config.sandbox.git_repo_url
        delete config.sandbox.git_branch
        delete config.sandbox.git_installation_id
      } else {
        const gitRepoUrl = sandboxGitRepoUrl.trim()
        const gitBranch = sandboxGitBranch.trim()
        const gitInstallationId = Number(sandboxGitInstallationId)

        if (
          gitRepoUrl &&
          (!Number.isFinite(gitInstallationId) || gitInstallationId <= 0)
        ) {
          toast.error(
            'GitHub installation is required when a repository is set',
          )
          return
        }
        if (!gitRepoUrl && gitBranch) {
          toast.error('Repository is required when a git branch is set')
          return
        }

        const existingSandboxConfig =
          config.sandbox && typeof config.sandbox === 'object'
            ? (config.sandbox as Record<string, any>)
            : {}

        const persistentImage = 'ghcr.io/everstacklabs/sandbox:fullstack'
        config.sandbox = {
          ...existingSandboxConfig,
          enabled: true,
          image:
            lifecycleMode === AgentLifecycleMode.PERSISTENT
              ? persistentImage
              : sandboxImage || undefined,
          cpu_limit: sandboxCpuLimit,
          memory_mb: sandboxMemoryMb,
          disk_mb: sandboxDiskMb,
          timeout_seconds: sandboxTimeoutSeconds,
          network_mode: sandboxNetworkMode,
          persistent: lifecycleMode === AgentLifecycleMode.PERSISTENT,
          ...(sandboxNetworkMode === 'whitelist' &&
          sandboxAllowedHosts.length > 0
            ? { allowed_hosts: sandboxAllowedHosts }
            : {}),
        }
        // Clear linked_session_id when creating new
        delete config.sandbox.linked_session_id

        if (gitRepoUrl) {
          config.sandbox.git_repo_url = gitRepoUrl
        } else {
          delete config.sandbox.git_repo_url
        }

        if (gitBranch) {
          config.sandbox.git_branch = gitBranch
        } else {
          delete config.sandbox.git_branch
        }

        if (Number.isFinite(gitInstallationId) && gitInstallationId > 0) {
          config.sandbox.git_installation_id = Math.trunc(gitInstallationId)
        } else {
          delete config.sandbox.git_installation_id
        }
      }
    } else {
      delete config.sandbox
    }

    // Browser automation config (nested under top-level "browser" key)
    if (sandboxEnabled && browserEnabled) {
      config.browser = {
        enabled: true,
        headless: browserHeadless,
      }
    } else {
      delete config.browser
    }

    if (disabledRuntimeTools.length > 0) {
      config.disabled_runtime_tools = disabledRuntimeTools
    } else {
      delete config.disabled_runtime_tools
    }

    const identityPayload =
      lifecycleMode === AgentLifecycleMode.PERSISTENT &&
      (soulMd.trim() || identityMd.trim() || userMd.trim() || roleMd.trim())
        ? {
            soulMd: soulMd.trim(),
            identityMd: identityMd.trim(),
            userMd: userMd.trim(),
            roleMd: roleMd.trim(),
          }
        : undefined

    try {
      if (isEditing && agent) {
        const updateParams: Parameters<typeof updateMutation.mutateAsync>[0] = {
          id: agent.id,
          name,
          model,
          description,
          systemPrompt,
          tools: explicitSelectedTools,
          config,
          maxTurns,
          maxToolCallsPerTurn,
          mode: modeValueToEnum(mode),
          maxSteps,
          taskPermissionMode: taskPermissionValueToEnum(taskPermission),
          hidden,
          color: color.trim() || undefined,
          workingDirectory: workingDirectoryValue,
          mentionAlias: mentionAliasValue,
          enabled,
          lifecycleMode,
          identity: identityPayload,
        }

        // Send sandboxConfig so the backend can auto-provision if
        // a sandbox is being added to a persistent agent for the first time.
        if (sandboxEnabled && lifecycleMode === AgentLifecycleMode.PERSISTENT) {
          if (sandboxMode === 'existing' && linkedSessionId) {
            updateParams.sandboxConfig = { linkedSessionId }
          } else {
            updateParams.sandboxConfig = {
              image:
                lifecycleMode === AgentLifecycleMode.PERSISTENT
                  ? 'ghcr.io/everstacklabs/sandbox:fullstack'
                  : sandboxImage || undefined,
              cpuLimit: sandboxCpuLimit,
              memoryMb: sandboxMemoryMb,
              diskMb: sandboxDiskMb,
              timeoutSeconds: sandboxTimeoutSeconds,
              networkMode: sandboxNetworkMode,
              ...(sandboxNetworkMode === 'whitelist' &&
              sandboxAllowedHosts.length > 0
                ? { allowedHosts: sandboxAllowedHosts }
                : {}),
              sshEnabled: false,
              gitRepoUrl: sandboxGitRepoUrl.trim() || undefined,
              gitBranch: sandboxGitBranch.trim() || undefined,
            }
          }
        }

        await updateMutation.mutateAsync(updateParams)
        toast.success('Agent updated')
      } else {
        const createParams: Parameters<typeof createMutation.mutateAsync>[0] = {
          name,
          model,
          description,
          systemPrompt,
          tools: explicitSelectedTools,
          config,
          maxTurns,
          maxToolCallsPerTurn,
          mode: modeValueToEnum(mode),
          maxSteps,
          taskPermissionMode: taskPermissionValueToEnum(taskPermission),
          hidden,
          color: color.trim() || undefined,
          workingDirectory: workingDirectoryValue,
          mentionAlias: mentionAliasValue,
          lifecycleMode,
        }

        // When sandbox is enabled and lifecycle is persistent, send
        // sandboxConfig + autoProvision so the backend provisions
        // the sandbox immediately after creation.
        if (sandboxEnabled && lifecycleMode === AgentLifecycleMode.PERSISTENT) {
          if (sandboxMode === 'existing' && linkedSessionId) {
            createParams.sandboxConfig = { linkedSessionId }
          } else {
            createParams.sandboxConfig = {
              image: sandboxImage || undefined,
              cpuLimit: sandboxCpuLimit,
              memoryMb: sandboxMemoryMb,
              diskMb: sandboxDiskMb,
              timeoutSeconds: sandboxTimeoutSeconds,
              networkMode: sandboxNetworkMode,
              ...(sandboxNetworkMode === 'whitelist' &&
              sandboxAllowedHosts.length > 0
                ? { allowedHosts: sandboxAllowedHosts }
                : {}),
              sshEnabled: false,
              gitRepoUrl: sandboxGitRepoUrl.trim() || undefined,
              gitBranch: sandboxGitBranch.trim() || undefined,
            }
          }
          createParams.autoProvision = true
        }

        await createMutation.mutateAsync(createParams)
        toast.success('Agent created')
      }
      onOpenChange(false)
    } catch (err) {
      // A plan cap is shown inline with an Upgrade link, not as an error.
      if (isPlanLimitError(err)) return
      toast.error(
        agentSaveErrorMessage(err, isEditing ? 'update' : 'create', name),
      )
    }
  }

  const toggleTool = (toolName: string) => {
    setSelectedTools((prev) =>
      prev.includes(toolName)
        ? prev.filter((t) => t !== toolName)
        : [...prev, toolName],
    )
  }

  const toggleRuntimeTool = (toolName: string) => {
    setDisabledRuntimeTools((prev) =>
      prev.includes(toolName)
        ? prev.filter((t) => t !== toolName)
        : [...prev, toolName],
    )
    setSelectedTools((prev) => prev.filter((t) => t !== toolName))
  }

  const addFallbackModel = () => {
    if (fallbackModelToAdd && !fallbackModels.includes(fallbackModelToAdd)) {
      setFallbackModels((prev) => [...prev, fallbackModelToAdd])
      setFallbackModelToAdd('')
    }
  }

  const removeFallbackModel = (m: string) => {
    setFallbackModels((prev) => prev.filter((fm) => fm !== m))
  }

  const moveFallbackModel = (index: number, direction: 'up' | 'down') => {
    setFallbackModels((prev) => {
      const next = [...prev]
      const swapIdx = direction === 'up' ? index - 1 : index + 1
      if (swapIdx < 0 || swapIdx >= next.length) return prev
      ;[next[index], next[swapIdx]] = [next[swapIdx], next[index]]
      return next
    })
  }

  const resolveAndInstallSkill = useCallback(async (spec: string) => {
    if (!spec.trim()) return
    setSkillResolving(true)
    try {
      const baseUrl = getApiBaseUrl()
      const res = await fetch(`${baseUrl}/v1/agents/skills/resolve`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ spec: spec.trim() }),
      })
      if (!res.ok) {
        const err = await res
          .json()
          .catch(() => ({ error: 'Failed to resolve skill' }))
        toast.error(err.error || 'Failed to resolve skill')
        return
      }
      const data = await res.json()
      const resolved: InstalledSkill[] = data.skills ?? []
      if (resolved.length === 0) {
        toast.error('No skills found')
        return
      }
      setSkills((prev) => {
        const existing = new Set(prev.map((s) => s.source))
        const newSkills = resolved.filter((s) => !existing.has(s.source))
        if (newSkills.length === 0) {
          toast.info('Skill already installed')
          return prev
        }
        toast.success(
          `Installed ${newSkills.length} skill${newSkills.length > 1 ? 's' : ''}`,
        )
        return [...prev, ...newSkills]
      })
      setSkillSpecInput('')
    } catch {
      toast.error('Failed to resolve skill')
    } finally {
      setSkillResolving(false)
    }
  }, [])

  const removeSkill = useCallback((source: string) => {
    setSkills((prev) => prev.filter((s) => s.source !== source))
  }, [])

  const installedNames = useMemo(
    () => new Set(skills.map((s) => s.name.toLowerCase())),
    [skills],
  )

  // Debounce skill search
  useEffect(() => {
    if (skillSearch.length === 0) {
      setDebouncedSkillSearch('')
      return
    }
    if (skillSearch.length < 2) return
    const timer = setTimeout(
      () => setDebouncedSkillSearch(skillSearch),
      Math.max(150, 350 - 50 * skillSearch.length),
    )
    return () => clearTimeout(timer)
  }, [skillSearch])

  // Fetch registry browse results
  const fetchRegistryBrowse = useCallback(
    async (view: RegistryView, page: number, append: boolean) => {
      setRegistryLoading(true)
      try {
        const baseUrl = getApiBaseUrl()
        const res = await fetch(
          `${baseUrl}/v1/agents/skills/registry/browse?view=${view}&page=${page}`,
        )
        if (!res.ok) return
        const data = await res.json()
        const newSkills: RegistrySkill[] = data.skills ?? []
        setRegistrySkills((prev) =>
          append ? [...prev, ...newSkills] : newSkills,
        )
        setRegistryHasMore(data.hasMore ?? false)
        setRegistryPage(page)
      } catch {
        /* noop */
      } finally {
        setRegistryLoading(false)
      }
    },
    [],
  )

  // Fetch search results
  useEffect(() => {
    if (!debouncedSkillSearch || debouncedSkillSearch.length < 2) {
      setSearchResults([])
      return
    }
    let cancelled = false
    setSearchLoading(true)
    const baseUrl = getApiBaseUrl()
    fetch(
      `${baseUrl}/v1/agents/skills/registry/search?q=${encodeURIComponent(debouncedSkillSearch)}&limit=50`,
    )
      .then((res) => (res.ok ? res.json() : null))
      .then((data) => {
        if (cancelled || !data) return
        setSearchResults(data.skills ?? [])
        setSearchCount(data.count ?? 0)
      })
      .catch(() => {})
      .finally(() => {
        if (!cancelled) setSearchLoading(false)
      })
    return () => {
      cancelled = true
    }
  }, [debouncedSkillSearch])

  // Load initial browse on tab open / view change
  useEffect(() => {
    if (activeTab === 'skills' && !debouncedSkillSearch) {
      fetchRegistryBrowse(registryView, 0, false)
    }
  }, [activeTab, registryView, debouncedSkillSearch, fetchRegistryBrowse])

  // Infinite scroll for registry browse — listens on the sheet's scroll container
  const handleSkillsScroll = useCallback(() => {
    if (!registryHasMore || registryLoading || debouncedSkillSearch) return
    // The sheet itself is the scroll container (SheetContent with overflow-y-auto)
    const el = skillsScrollRef.current?.closest(
      '[data-radix-scroll-area-viewport], [class*="overflow-y-auto"]',
    ) as HTMLElement | null
    if (!el) return
    const { scrollTop, scrollHeight, clientHeight } = el
    if (scrollHeight - scrollTop - clientHeight < 300) {
      fetchRegistryBrowse(registryView, registryPage + 1, true)
    }
  }, [
    registryHasMore,
    registryLoading,
    debouncedSkillSearch,
    registryView,
    registryPage,
    fetchRegistryBrowse,
  ])

  useEffect(() => {
    if (activeTab !== 'skills') return
    // Find the sheet scroll container
    const sentinel = skillsScrollRef.current
    const el = sentinel?.closest(
      '[data-radix-scroll-area-viewport], [class*="overflow-y-auto"]',
    ) as HTMLElement | null
    if (!el) return
    el.addEventListener('scroll', handleSkillsScroll)
    return () => el.removeEventListener('scroll', handleSkillsScroll)
  }, [handleSkillsScroll, activeTab])

  const displayedRegistrySkills = debouncedSkillSearch
    ? searchResults
    : registrySkills
  const isRegistryLoading = debouncedSkillSearch
    ? searchLoading
    : registryLoading

}
