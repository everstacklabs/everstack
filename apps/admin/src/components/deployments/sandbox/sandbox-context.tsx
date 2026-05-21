import { createContext, useContext, useMemo, type ReactNode } from 'react'
import { useSandboxInstances } from '@/hooks/deployments/use-sandbox'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import type { SandboxInstance } from '@/server/sandbox'
import { useNavigate } from '@tanstack/react-router'
import { isSandboxRunning, sandboxStatusLabel } from './lifecycle'

// ─── Context ─────────────────────────────────────────────────────────

interface SandboxContextValue {
    instances: SandboxInstance[]
    isLoading: boolean
    selectedSessionId: string
    selectedSandboxId: string
    setSelectedSessionId: (id: string) => void
    setSelectedSandboxId: (id: string) => void
    activeSessionId: string | undefined
    activeSandboxId: string | undefined
}

const SandboxContext = createContext<SandboxContextValue | null>(null)

export function useSandboxContext(): SandboxContextValue {
    const ctx = useContext(SandboxContext)
    if (!ctx) {
        throw new Error('useSandboxContext must be used within a SandboxProvider')
    }
    return ctx
}

// ─── Provider ────────────────────────────────────────────────────────

interface SandboxProviderProps {
    children: ReactNode
    initialSessionId?: string
    initialSandboxId?: string
}

export function SandboxProvider({ children, initialSessionId, initialSandboxId }: SandboxProviderProps) {
    const { data, isLoading } = useSandboxInstances()
    const instances = data?.instances ?? []
    const navigate = useNavigate({ from: '/deployments/sandboxes/' })

    const selectedSessionId = initialSessionId ?? ''
    const selectedSandboxId = initialSandboxId ?? ''

    const setSelectedSessionId = (id: string) => {
        const inst = instances.find((i) => i.sessionId === id)
        navigate({
            search: (prev) => ({
                ...prev,
                sessionId: id || undefined,
                sandboxId: inst?.id || undefined,
            }),
        })
    }

    const setSelectedSandboxId = (id: string) => {
        const inst = instances.find((i) => i.id === id)
        navigate({
            search: (prev) => ({
                ...prev,
                sandboxId: id || undefined,
                sessionId: inst?.sessionId || undefined,
            }),
        })
    }

    const { activeSessionId, activeSandboxId } = useMemo(() => {
        const runningInstances = instances.filter(isSandboxRunning)
        const runningSessionIds = new Set(runningInstances.map((i) => i.sessionId))

        // Check if the selected session is still running
        const validSession = selectedSessionId && runningSessionIds.has(selectedSessionId)
            ? selectedSessionId
            : undefined

        // Check if the selected sandbox is still running
        const validSandbox = selectedSandboxId && instances.find((i) => i.id === selectedSandboxId)
            ? selectedSandboxId
            : undefined

        // Derive from valid session
        if (validSession) {
            const inst = instances.find((i) => i.sessionId === validSession)
            return { activeSessionId: validSession, activeSandboxId: inst?.id }
        }

        // Derive from valid sandbox
        if (validSandbox) {
            const inst = instances.find((i) => i.id === validSandbox)
            return {
                activeSessionId: inst?.sessionId,
                activeSandboxId: validSandbox,
            }
        }

        // Fallback to first running instance
        const first = runningInstances[0]
        return {
            activeSessionId: first?.sessionId,
            activeSandboxId: first?.id,
        }
    }, [instances, selectedSessionId, selectedSandboxId])

    const value = useMemo<SandboxContextValue>(
        () => ({
            instances,
            isLoading,
            selectedSessionId,
            selectedSandboxId,
            setSelectedSessionId,
            setSelectedSandboxId,
            activeSessionId,
            activeSandboxId,
        }),
        // eslint-disable-next-line react-hooks/exhaustive-deps
        [instances, isLoading, selectedSessionId, selectedSandboxId, activeSessionId, activeSandboxId],
    )

    return <SandboxContext.Provider value={value}>{children}</SandboxContext.Provider>
}

// ─── Session Picker ──────────────────────────────────────────────────

function formatInstanceLabel(inst: SandboxInstance): string {
    const name = inst.name?.trim()
    if (name) {
        return `${name} (${inst.image})`
    }
    const prefix = inst.sessionId.length > 12 ? inst.sessionId.slice(0, 12) + '...' : inst.sessionId
    return `${prefix} (${inst.image})`
}

// AgentHealthDot renders a small colored dot indicating the in-guest
// agent's most recent /health probe outcome (Phase 1, surfaced through
// the backend chain by UI-B). The picker shows this next to the
// SelectValue label so an unresponsive VM is visible without opening
// Shell or Logs.
//
// Color semantics:
//   - undefined (legacy response): green/healthy — don't false-alarm on
//     responses that pre-date the field rollout.
//   - true: green/healthy.
//   - false: red/unhealthy. Tooltip surfaces the diagnostic intent.
function AgentHealthDot({ healthy }: { healthy?: boolean }) {
    const isUnhealthy = healthy === false
    return (
        <span
            className={`inline-block size-1.5 rounded-full mr-1.5 ${
                isUnhealthy ? 'bg-red-400' : 'bg-green-400'
            }`}
            title={
                isUnhealthy
                    ? 'In-guest agent is not responding to /health probes. Shell and Exec may hang. Reconnect via the Shell tab to trigger a fresh probe.'
                    : 'In-guest agent is healthy'
            }
        />
    )
}

export function SandboxSessionPicker() {
    const { instances, activeSandboxId, setSelectedSandboxId } = useSandboxContext()
    const runningInstances = instances.filter(isSandboxRunning)
    const activeInstance = runningInstances.find((i) => i.id === activeSandboxId)

    return (
        <>
            <label className="text-xs text-white/50">Sandbox:</label>
            <Select
                value={activeSandboxId ?? ''}
                onValueChange={(value) => setSelectedSandboxId(value)}
                disabled={runningInstances.length === 0}
            >
                <SelectTrigger className="bg-brand-main-800 border-brand-main-600 text-white text-sm min-w-[200px] h-8">
                    <span className="flex items-center min-w-0">
                        {activeInstance && <AgentHealthDot healthy={activeInstance.agentHealthy} />}
                        <SelectValue placeholder={runningInstances.length === 0 ? 'No active sandboxes' : 'Select a sandbox...'} />
                    </span>
                </SelectTrigger>
                <SelectContent>
                    {runningInstances.map((inst) => (
                        <SelectItem key={inst.id} value={inst.id}>
                            <span className="flex items-center">
                                <AgentHealthDot healthy={inst.agentHealthy} />
                                {formatInstanceLabel(inst)}
                            </span>
                        </SelectItem>
                    ))}
                </SelectContent>
            </Select>
        </>
    )
}

// ─── Sandbox Picker (for events tab — selects by sandbox ID) ─────────

export function SandboxPicker() {
    const { instances, activeSandboxId, setSelectedSandboxId } = useSandboxContext()

    return (
        <>
            <label className="text-xs text-white/50">Sandbox:</label>
            <Select
                value={activeSandboxId ?? ''}
                onValueChange={(value) => setSelectedSandboxId(value)}
                disabled={instances.length === 0}
            >
                <SelectTrigger className="bg-brand-main-800 border-brand-main-600 text-white text-sm min-w-[200px] h-8">
                    <SelectValue placeholder={instances.length === 0 ? 'No sandboxes' : 'Select a sandbox...'} />
                </SelectTrigger>
                <SelectContent>
                    {instances.map((inst) => (
                        <SelectItem key={inst.id} value={inst.id}>
                            {inst.name?.trim()
                                ? `${inst.name} (${sandboxStatusLabel(inst)})`
                                : `${inst.id.length > 16 ? inst.id.slice(0, 16) + '...' : inst.id} (${sandboxStatusLabel(inst)})`
                            }
                        </SelectItem>
                    ))}
                </SelectContent>
            </Select>
        </>
    )
}
