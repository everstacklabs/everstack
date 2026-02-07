import { useState, useMemo } from 'react'
import { X, ChevronUp, ChevronDown } from 'lucide-react'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { useCreateAgent, useUpdateAgent } from '@/hooks/deployments/use-agents'
import { useFunctions } from '@/hooks/deployments/use-functions'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import type { AgentDefinition } from '@/server/agents'

const {
    Dialog, DialogContent, DialogTitle, DialogDescription,
    Button, Input, Label, Textarea, Switch,
    Select, SelectTrigger, SelectValue, SelectContent, SelectItem, SelectGroup, SelectLabel,
} = ui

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
        if (!sb) return { enabled: false, image: '', cpuLimit: 1, memoryMb: 512, diskMb: 1024, timeoutSeconds: 300, networkMode: 'deny' }
        return {
            enabled: sb.enabled === true,
            image: typeof sb.image === 'string' ? sb.image : '',
            cpuLimit: typeof sb.cpu_limit === 'number' ? sb.cpu_limit : 1,
            memoryMb: typeof sb.memory_mb === 'number' ? sb.memory_mb : 512,
            diskMb: typeof sb.disk_mb === 'number' ? sb.disk_mb : 1024,
            timeoutSeconds: typeof sb.timeout_seconds === 'number' ? sb.timeout_seconds : 300,
            networkMode: typeof sb.network_mode === 'string' ? sb.network_mode : 'deny',
        }
    } catch {
        return { enabled: false, image: '', cpuLimit: 1, memoryMb: 512, diskMb: 1024, timeoutSeconds: 300, networkMode: 'deny' }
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

export function AgentFormDialog({ open, onOpenChange, agent }: AgentFormProps) {
    const isEditing = !!agent
    const createMutation = useCreateAgent()
    const updateMutation = useUpdateAgent()
    const { data: functions = [] } = useFunctions()
    const { data: gatewayModels = [], isLoading: modelsLoading } = useGatewayModels()

    const [name, setName] = useState(agent?.name ?? '')
    const [model, setModel] = useState(agent?.model ?? '')
    const [description, setDescription] = useState(agent?.description ?? '')
    const [systemPrompt, setSystemPrompt] = useState(agent?.systemPrompt ?? '')
    const [maxTurns, setMaxTurns] = useState(agent?.maxTurns ?? 25)
    const [maxToolCallsPerTurn, setMaxToolCallsPerTurn] = useState(agent?.maxToolCallsPerTurn ?? 10)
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

    const existingFallback = parseExistingFallbackConfig(agent)
    const [fallbackEnabled, setFallbackEnabled] = useState(existingFallback.enabled)
    const [fallbackModels, setFallbackModels] = useState<string[]>(existingFallback.models)
    const [fallbackModelToAdd, setFallbackModelToAdd] = useState('')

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

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault()
        if (!name || !model) {
            toast.error('Name and model are required')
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
            config.sandbox = {
                enabled: true,
                image: sandboxImage || undefined,
                cpu_limit: sandboxCpuLimit,
                memory_mb: sandboxMemoryMb,
                disk_mb: sandboxDiskMb,
                timeout_seconds: sandboxTimeoutSeconds,
                network_mode: sandboxNetworkMode,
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
