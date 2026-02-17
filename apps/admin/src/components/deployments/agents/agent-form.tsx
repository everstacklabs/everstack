import { useState, useMemo, useEffect } from 'react'
import { X, ChevronUp, ChevronDown } from 'lucide-react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { useCreateAgent, useUpdateAgent } from '@/hooks/deployments/use-agents'
import { useFunctions } from '@/hooks/deployments/use-functions'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import { useGitHubInstallations, useGitHubRepositories, useGitHubBranches } from '@/hooks/integrations/use-github'
import { AgentMode, TaskPermissionMode, type AgentDefinition } from '@/server/agents'

const {
    Sheet, SheetContent, SheetHeader, SheetTitle, SheetBody,
    Button, Input, Label, Textarea, Switch,
    Select, SelectTrigger, SelectValue, SelectContent, SelectItem, SelectGroup, SelectLabel,
    Tabs, TabsContent, TabsList, TabsTrigger,
} = ui

const brandSelectTriggerClass = 'w-full bg-brand-main-900/60 border-brand-main-600 text-zinc-200'
const brandSelectContentClass = 'bg-brand-main-900 border-brand-main-600 text-zinc-200'
const brandInputClass = 'bg-brand-main-900 border-brand-main-600'
const brandTextareaClass = 'bg-brand-main-900 border-brand-main-600 focus-visible:border-brand-secondary-500 focus-visible:ring-brand-secondary-500 focus-visible:ring-[1px]'
const DEFAULT_MAX_STEPS = ''
const DEFAULT_WORKING_DIRECTORY = '/workspace'
const DEFAULT_AGENT_COLOR = '#64748b'

type AgentModeValue = 'primary' | 'subagent'
type TaskPermissionValue = 'ask' | 'always' | 'deny'

interface AgentFormProps {
    open: boolean
    onOpenChange: (open: boolean) => void
    agent?: AgentDefinition | null
}

function parseExistingSpawnConfig(agent?: AgentDefinition | null) {
    try {
        const cfg = agent?.config as Record<string, any> | undefined
        const spawn = cfg?.spawn as Record<string, any> | undefined
        if (!spawn) return { enabled: false, maxDepth: 3, maxTotalSpawns: 10, childTimeout: 120, tokenBudget: 100000 }
        return {
            enabled: spawn.enabled === true,
            maxDepth: typeof spawn.maxDepth === 'number' ? spawn.maxDepth : 3,
            maxTotalSpawns: typeof spawn.maxTotalSpawns === 'number' ? spawn.maxTotalSpawns : 10,
            childTimeout: typeof spawn.childTimeout === 'number' ? spawn.childTimeout : 120,
            tokenBudget: typeof spawn.totalTokenBudget === 'number' ? spawn.totalTokenBudget : 100000,
        }
    } catch {
        return { enabled: false, maxDepth: 3, maxTotalSpawns: 10, childTimeout: 120, tokenBudget: 100000 }
    }
}

function parseExistingSandboxConfig(agent?: AgentDefinition | null) {
    try {
        const cfg = agent?.config as Record<string, any> | undefined
        const sb = cfg?.sandbox as Record<string, any> | undefined
        if (!sb) {
            return {
                enabled: false,
                image: '',
                cpuLimit: 1,
                memoryMb: 512,
                diskMb: 1024,
                timeoutSeconds: 300,
                networkMode: 'whitelist',
                allowedHosts: [] as string[],
                gitRepoUrl: '',
                gitBranch: '',
                gitInstallationId: 0,
            }
        }

        const cpuLimit = Number(sb.cpu_limit ?? sb.cpuLimit)
        const memoryMb = Number(sb.memory_mb ?? sb.memoryMb)
        const diskMb = Number(sb.disk_mb ?? sb.diskMb)
        const timeoutSeconds = Number(sb.timeout_seconds ?? sb.timeoutSeconds)
        const gitInstallationId = Number(sb.git_installation_id ?? sb.gitInstallationId)

        return {
            enabled: sb.enabled === true,
            image: typeof sb.image === 'string' ? sb.image : '',
            cpuLimit: Number.isFinite(cpuLimit) && cpuLimit > 0 ? cpuLimit : 1,
            memoryMb: Number.isFinite(memoryMb) && memoryMb > 0 ? memoryMb : 512,
            diskMb: Number.isFinite(diskMb) && diskMb > 0 ? diskMb : 1024,
            timeoutSeconds: Number.isFinite(timeoutSeconds) && timeoutSeconds > 0 ? timeoutSeconds : 300,
            networkMode: typeof sb.network_mode === 'string'
                ? sb.network_mode
                : (typeof sb.networkMode === 'string' ? sb.networkMode : 'deny'),
            allowedHosts: Array.isArray(sb.allowed_hosts)
                ? sb.allowed_hosts.filter((h: any) => typeof h === 'string')
                : (Array.isArray(sb.allowedHosts)
                    ? sb.allowedHosts.filter((h: any) => typeof h === 'string')
                    : []),
            gitRepoUrl: typeof sb.git_repo_url === 'string'
                ? sb.git_repo_url
                : (typeof sb.gitRepoUrl === 'string' ? sb.gitRepoUrl : ''),
            gitBranch: typeof sb.git_branch === 'string'
                ? sb.git_branch
                : (typeof sb.gitBranch === 'string' ? sb.gitBranch : ''),
            gitInstallationId: Number.isFinite(gitInstallationId) && gitInstallationId > 0
                ? Math.trunc(gitInstallationId)
                : 0,
        }
    } catch {
        return {
            enabled: false,
            image: '',
            cpuLimit: 1,
            memoryMb: 512,
            diskMb: 1024,
            timeoutSeconds: 300,
            networkMode: 'deny',
            gitRepoUrl: '',
            gitBranch: '',
            gitInstallationId: 0,
        }
    }
}

function parseExistingFallbackConfig(agent?: AgentDefinition | null) {
    try {
        const cfg = agent?.config as Record<string, any> | undefined
        const fb = cfg?.fallback as Record<string, any> | undefined
        if (!fb) return { enabled: false, models: [] as string[] }
        return {
            enabled: fb.enabled === true,
            models: Array.isArray(fb.models) ? fb.models.filter((m: any) => typeof m === 'string') : [],
        }
    } catch {
        return { enabled: false, models: [] as string[] }
    }
}

function parseExistingAPIType(agent?: AgentDefinition | null): string {
    try {
        const cfg = agent?.config as Record<string, any> | undefined
        if (cfg?.api_type === 'responses') return 'responses'
    } catch { /* ignore */ }
    return 'chat_completions'
}

function modeEnumToValue(mode: AgentMode | undefined): AgentModeValue {
    if (mode === AgentMode.SUBAGENT) return 'subagent'
    return 'primary'
}

function modeValueToEnum(mode: AgentModeValue): AgentMode {
    return mode === 'subagent' ? AgentMode.SUBAGENT : AgentMode.PRIMARY
}

function taskPermissionEnumToValue(mode: TaskPermissionMode | undefined): TaskPermissionValue {
    if (mode === TaskPermissionMode.ALWAYS) return 'always'
    if (mode === TaskPermissionMode.DENY) return 'deny'
    return 'ask'
}

function taskPermissionValueToEnum(mode: TaskPermissionValue): TaskPermissionMode {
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
    if (typeof agent.maxSteps === 'number' && Number.isFinite(agent.maxSteps) && agent.maxSteps > 0) {
        return String(agent.maxSteps)
    }
    return DEFAULT_MAX_STEPS
}

function normalizeHexColor(value: string): string | null {
    const raw = value.trim()
    if (!raw) return null

    if (/^#[0-9a-f]{3}$/i.test(raw)) {
        const [, r, g, b] = raw.match(/^#([0-9a-f])([0-9a-f])([0-9a-f])$/i) ?? []
        if (!r || !g || !b) return null
        return `#${r}${r}${g}${g}${b}${b}`.toLowerCase()
    }

    if (/^#[0-9a-f]{6}$/i.test(raw)) {
        return raw.toLowerCase()
    }

    return null
}

function parseGitHubRepo(value: string): { owner: string; repo: string; fullName: string } | null {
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

export function AgentFormDialog({ open, onOpenChange, agent }: AgentFormProps) {
    const isEditing = !!agent
    const createMutation = useCreateAgent()
    const updateMutation = useUpdateAgent()
    const { data: functions = [] } = useFunctions()
    const { data: gatewayModels = [], isLoading: modelsLoading } = useGatewayModels()
    const { data: gitHubInstallations = [], isLoading: gitHubInstallationsLoading } = useGitHubInstallations()

    const [name, setName] = useState(agent?.name ?? '')
    const [model, setModel] = useState(agent?.model ?? '')
    const [description, setDescription] = useState(agent?.description ?? '')
    const [systemPrompt, setSystemPrompt] = useState(agent?.systemPrompt ?? '')
    const [maxTurns, setMaxTurns] = useState(agent?.maxTurns ?? 25)
    const [maxToolCallsPerTurn, setMaxToolCallsPerTurn] = useState(agent?.maxToolCallsPerTurn ?? 10)
    const [mode, setMode] = useState<AgentModeValue>(modeEnumToValue(agent?.mode))
    const [maxStepsInput, setMaxStepsInput] = useState(parseMaxStepsInput(agent))
    const [taskPermission, setTaskPermission] = useState<TaskPermissionValue>(taskPermissionEnumToValue(agent?.taskPermissionMode))
    const [hidden, setHidden] = useState(parseExistingHidden(agent))
    const [color, setColor] = useState(agent?.color ?? '')
    const [workingDirectory, setWorkingDirectory] = useState(agent?.workingDirectory ?? DEFAULT_WORKING_DIRECTORY)
    const [mentionAlias, setMentionAlias] = useState(agent?.mentionAlias ?? '')
    const [enabled, setEnabled] = useState(agent?.enabled ?? true)
    const [selectedTools, setSelectedTools] = useState<string[]>(agent?.tools ?? [])
    const [apiType, setApiType] = useState(parseExistingAPIType(agent))

    const existingSpawn = parseExistingSpawnConfig(agent)
    const [spawnEnabled, setSpawnEnabled] = useState(existingSpawn.enabled)
    const [spawnMaxDepth, setSpawnMaxDepth] = useState(existingSpawn.maxDepth)
    const [spawnMaxTotalSpawns, setSpawnMaxTotalSpawns] = useState(existingSpawn.maxTotalSpawns)
    const [spawnChildTimeout, setSpawnChildTimeout] = useState(existingSpawn.childTimeout)
    const [spawnTokenBudget, setSpawnTokenBudget] = useState(existingSpawn.tokenBudget)

    const existingSandbox = parseExistingSandboxConfig(agent)
    const [sandboxEnabled, setSandboxEnabled] = useState(existingSandbox.enabled)
    const [sandboxImage, setSandboxImage] = useState(existingSandbox.image)
    const [sandboxCpuLimit, setSandboxCpuLimit] = useState(existingSandbox.cpuLimit)
    const [sandboxMemoryMb, setSandboxMemoryMb] = useState(existingSandbox.memoryMb)
    const [sandboxDiskMb, setSandboxDiskMb] = useState(existingSandbox.diskMb)
    const [sandboxTimeoutSeconds, setSandboxTimeoutSeconds] = useState(existingSandbox.timeoutSeconds)
    const [sandboxNetworkMode, setSandboxNetworkMode] = useState(existingSandbox.networkMode)
    const [sandboxAllowedHosts, setSandboxAllowedHosts] = useState<string[]>(existingSandbox.allowedHosts ?? [])
    const [sandboxHostInput, setSandboxHostInput] = useState('')
    const [sandboxGitRepoUrl, setSandboxGitRepoUrl] = useState(existingSandbox.gitRepoUrl)
    const [sandboxGitBranch, setSandboxGitBranch] = useState(existingSandbox.gitBranch)
    const [sandboxGitInstallationId, setSandboxGitInstallationId] = useState(
        existingSandbox.gitInstallationId > 0 ? String(existingSandbox.gitInstallationId) : '',
    )

    const existingFallback = parseExistingFallbackConfig(agent)
    const [fallbackEnabled, setFallbackEnabled] = useState(existingFallback.enabled)
    const [fallbackModels, setFallbackModels] = useState<string[]>(existingFallback.models)
    const [fallbackModelToAdd, setFallbackModelToAdd] = useState('')
    const [activeTab, setActiveTab] = useState('basics')
    const [gitRepoSearch, setGitRepoSearch] = useState('')
    const colorPickerValue = normalizeHexColor(color) ?? DEFAULT_AGENT_COLOR

    // Determine if the selected model is from an OpenAI provider
    const isOpenAIModel = useMemo(() => {
        if (!model || gatewayModels.length === 0) return false
        const openaiGroup = gatewayModels.find(
            (g) => g.provider.toLowerCase().includes('openai')
        )
        return openaiGroup?.models.includes(model) ?? false
    }, [model, gatewayModels])

    // Available fallback models (exclude the primary model)
    const availableFallbackModels = useMemo(() => {
        return gatewayModels.map((g) => ({
            ...g,
            models: g.models.filter((m) => m !== model && !fallbackModels.includes(m)),
        })).filter((g) => g.models.length > 0)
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
    const { data: gitHubReposData, isLoading: gitHubReposLoading } = useGitHubRepositories(
        Number.isFinite(selectedGitInstallationId) ? selectedGitInstallationId : 0,
        repoQueryOptions,
    )
    const { data: gitHubBranches = [], isLoading: gitHubBranchesLoading } = useGitHubBranches(
        Number.isFinite(selectedGitInstallationId) ? selectedGitInstallationId : 0,
        parsedSandboxRepo?.owner ?? '',
        parsedSandboxRepo?.repo ?? '',
        { page: 1, perPage: 100 },
    )
    const gitHubRepos = gitHubReposData?.repositories ?? []
    const selectedRepoIsInList = useMemo(
        () => !!parsedSandboxRepo && gitHubRepos.some((repo) => repo.fullName === parsedSandboxRepo.fullName),
        [gitHubRepos, parsedSandboxRepo],
    )
    const selectedGitInstallationExists = useMemo(
        () => gitHubInstallations.some((inst) => String(inst.installationId) === sandboxGitInstallationId),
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
        setSelectedTools(agent?.tools ?? [])
        setApiType(parseExistingAPIType(agent))

        setSpawnEnabled(spawn.enabled)
        setSpawnMaxDepth(spawn.maxDepth)
        setSpawnMaxTotalSpawns(spawn.maxTotalSpawns)
        setSpawnChildTimeout(spawn.childTimeout)
        setSpawnTokenBudget(spawn.tokenBudget)

        setSandboxEnabled(sb.enabled)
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
        setSandboxGitInstallationId(sb.gitInstallationId > 0 ? String(sb.gitInstallationId) : '')

        setFallbackEnabled(fallback.enabled)
        setFallbackModels(fallback.models)
        setFallbackModelToAdd('')
        setActiveTab('basics')
        setGitRepoSearch('')
    }, [open, agent?.id])

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault()
        if (!name || !model) {
            toast.error('Name and model are required')
            return
        }

        const maxStepsValue = Number(maxStepsInput)
        const maxSteps = Number.isFinite(maxStepsValue) && maxStepsValue > 0 ? Math.trunc(maxStepsValue) : undefined
        const workingDirectoryValue = workingDirectory.trim() || undefined
        const mentionAliasValue = mentionAlias.trim() || undefined

        if (mentionAliasValue && !/^[a-z0-9_-]+$/i.test(mentionAliasValue)) {
            toast.error('Mention alias may only contain letters, numbers, "-" and "_"')
            return
        }

        const config: Record<string, any> = {
            ...(agent?.config as Record<string, any> ?? {}),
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
            }
        } else {
            delete config.spawn
        }

        if (sandboxEnabled) {
            const gitRepoUrl = sandboxGitRepoUrl.trim()
            const gitBranch = sandboxGitBranch.trim()
            const gitInstallationId = Number(sandboxGitInstallationId)

            if (gitRepoUrl && (!Number.isFinite(gitInstallationId) || gitInstallationId <= 0)) {
                toast.error('GitHub installation is required when a repository is set')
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

            config.sandbox = {
                ...existingSandboxConfig,
                enabled: true,
                image: sandboxImage || undefined,
                cpu_limit: sandboxCpuLimit,
                memory_mb: sandboxMemoryMb,
                disk_mb: sandboxDiskMb,
                timeout_seconds: sandboxTimeoutSeconds,
                network_mode: sandboxNetworkMode,
                ...(sandboxNetworkMode === 'whitelist' && sandboxAllowedHosts.length > 0
                    ? { allowed_hosts: sandboxAllowedHosts }
                    : {}),
            }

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
        } else {
            delete config.sandbox
        }

        try {
            if (isEditing && agent) {
                await updateMutation.mutateAsync({
                    id: agent.id,
                    name,
                    model,
                    description,
                    systemPrompt,
                    tools: selectedTools,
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
                })
                toast.success('Agent updated')
            } else {
                await createMutation.mutateAsync({
                    name,
                    model,
                    description,
                    systemPrompt,
                    tools: selectedTools,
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
                })
                toast.success('Agent created')
            }
            onOpenChange(false)
        } catch (err) {
            toast.error(isEditing ? 'Failed to update agent' : 'Failed to create agent')
        }
    }

    const toggleTool = (toolName: string) => {
        setSelectedTools((prev) =>
            prev.includes(toolName) ? prev.filter((t) => t !== toolName) : [...prev, toolName]
        )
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

}
