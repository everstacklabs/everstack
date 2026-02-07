import { useQuery, useMutation, useQueryClient, type UseQueryResult, type UseMutationResult } from '@tanstack/react-query'
import {
    getSandboxOverview,
    listSandboxInstances,
    destroySandbox,
    createSandbox,
    listSandboxExecutions,
    snakeToCamel,
    type SandboxOverview,
    type SandboxInstance,
    type SandboxExecution,
    type SandboxStats,
    type CreateSandboxParams,
    type CreateSandboxResponse,
} from '@/server/sandbox'
import { useSession } from '@/hooks/auth/use-auth'
import { useState, useCallback, useRef, useEffect } from 'react'
import { getApiBaseUrl } from '@/lib/api-url'

const SANDBOX_OVERVIEW_KEY = ['sandbox-overview']
const SANDBOX_INSTANCES_KEY = ['sandbox-instances']
const SANDBOX_EXECUTIONS_KEY = ['sandbox-executions']

function useOrganizationId(): string {
    const { data: session } = useSession()
    return session?.user?.organizations?.[0]?.id ?? ''
}

// ─── Query Hooks ────────────────────────────────────────────────────

export function useSandboxOverview(): UseQueryResult<SandboxOverview, Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...SANDBOX_OVERVIEW_KEY, orgId],
        queryFn: () => getSandboxOverview(orgId),
        enabled: !!orgId,
        refetchInterval: 5000,
    })
}

export function useSandboxInstances(
    opts?: { status?: string; limit?: number; offset?: number }
): UseQueryResult<{ instances: SandboxInstance[]; total: number }, Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...SANDBOX_INSTANCES_KEY, orgId, opts],
        queryFn: () => listSandboxInstances(orgId, opts),
        enabled: !!orgId,
        refetchInterval: 5000,
    })
}

export function useSandboxExecutions(
    sandboxId: string,
    opts?: { limit?: number; offset?: number }
): UseQueryResult<{ executions: SandboxExecution[]; total: number }, Error> {
    const orgId = useOrganizationId()

    return useQuery({
        queryKey: [...SANDBOX_EXECUTIONS_KEY, orgId, sandboxId, opts],
        queryFn: () => listSandboxExecutions(orgId, sandboxId, opts),
        enabled: !!orgId && !!sandboxId,
    })
}

// ─── Mutation Hooks ─────────────────────────────────────────────────

export function useDestroySandbox(): UseMutationResult<{ success: boolean }, Error, string> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (sessionId: string) => destroySandbox(orgId, sessionId),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: SANDBOX_INSTANCES_KEY })
            queryClient.invalidateQueries({ queryKey: SANDBOX_OVERVIEW_KEY })
        },
    })
}

export function useCreateSandbox(): UseMutationResult<CreateSandboxResponse, Error, CreateSandboxParams> {
    const queryClient = useQueryClient()
    const orgId = useOrganizationId()

    return useMutation({
        mutationFn: (params: CreateSandboxParams) =>
            createSandbox({ ...params, tenantId: params.tenantId ?? orgId }),
        onSuccess: () => {
            queryClient.invalidateQueries({ queryKey: SANDBOX_INSTANCES_KEY })
            queryClient.invalidateQueries({ queryKey: SANDBOX_OVERVIEW_KEY })
        },
    })
}

// ─── SSE Hooks ──────────────────────────────────────────────────────

export function useSandboxLogs(sessionId: string | undefined) {
    const [logs, setLogs] = useState<string[]>([])
    const [isStreaming, setIsStreaming] = useState(false)
    const abortRef = useRef<AbortController | null>(null)

    const startStreaming = useCallback(() => {
        if (!sessionId || isStreaming) return

        setIsStreaming(true)
        const baseUrl = getApiBaseUrl()
        const url = `${baseUrl}/v1/sandbox/${sessionId}/logs/stream`
        const controller = new AbortController()
        abortRef.current = controller

        ;(async () => {
            try {
                const response = await fetch(url, { signal: controller.signal })
                if (!response.ok || !response.body) {
                    setIsStreaming(false)
                    return
                }

                const reader = response.body.getReader()
                const decoder = new TextDecoder()
                let buffer = ''

                while (true) {
                    const { done, value } = await reader.read()
                    if (done) break

                    buffer += decoder.decode(value, { stream: true })
                    const lines = buffer.split('\n')
                    buffer = lines.pop() ?? ''

                    let currentEvent = ''
                    for (const line of lines) {
                        if (line.startsWith('event: ')) {
                            currentEvent = line.slice(7).trim()
                            continue
                        }
                        if (!line.startsWith('data: ')) continue
                        // Skip error events
                        if (currentEvent === 'error') {
                            currentEvent = ''
                            continue
                        }
                        currentEvent = ''
                        const jsonStr = line.slice(6).trim()
                        if (!jsonStr) continue

                        try {
                            const parsed = JSON.parse(jsonStr) as { line?: string }
                            if (parsed.line) setLogs((prev) => [...prev, parsed.line!])
                        } catch {
                            // skip malformed
                        }
                    }
                }
            } catch (err) {
                if ((err as Error).name !== 'AbortError') {
                    console.error('Sandbox logs stream error:', err)
                }
            } finally {
                setIsStreaming(false)
                abortRef.current = null
            }
        })()
    }, [sessionId, isStreaming])

    const stopStreaming = useCallback(() => {
        abortRef.current?.abort()
    }, [])

    const clearLogs = useCallback(() => {
        setLogs([])
    }, [])

    // Auto-start streaming when a sessionId becomes available so logs
    // appear immediately without requiring the user to click "Stream".
    useEffect(() => {
        if (sessionId && !isStreaming) {
            startStreaming()
        }
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [sessionId])

    useEffect(() => {
        return () => {
            abortRef.current?.abort()
        }
    }, [])

    return { logs, isStreaming, startStreaming, stopStreaming, clearLogs }
}

export function useSandboxStatsStream(sessionId: string | undefined) {
    const [stats, setStats] = useState<SandboxStats[]>([])
    const [isStreaming, setIsStreaming] = useState(false)
    const abortRef = useRef<AbortController | null>(null)

    const start = useCallback(() => {
        if (!sessionId || isStreaming) return

        setIsStreaming(true)
        const baseUrl = getApiBaseUrl()
        const url = `${baseUrl}/v1/sandbox/${sessionId}/stats/stream`
        const controller = new AbortController()
        abortRef.current = controller

        ;(async () => {
            try {
                const response = await fetch(url, { signal: controller.signal })
                if (!response.ok || !response.body) {
                    setIsStreaming(false)
                    return
                }

                const reader = response.body.getReader()
                const decoder = new TextDecoder()
                let buffer = ''

                while (true) {
                    const { done, value } = await reader.read()
                    if (done) break

                    buffer += decoder.decode(value, { stream: true })
                    const lines = buffer.split('\n')
                    buffer = lines.pop() ?? ''

                    let currentEvent = ''
                    for (const line of lines) {
                        if (line.startsWith('event: ')) {
                            currentEvent = line.slice(7).trim()
                            continue
                        }
                        if (!line.startsWith('data: ')) continue
                        // Skip error events — only process stats
                        if (currentEvent === 'error') {
                            currentEvent = ''
                            continue
                        }
                        currentEvent = ''
                        const jsonStr = line.slice(6).trim()
                        if (!jsonStr) continue

                        try {
                            const parsed = snakeToCamel<SandboxStats>(JSON.parse(jsonStr))
                            // Validate that it's actually stats data (has cpu_percent)
                            if (parsed.cpuPercent == null) continue
                            setStats((prev) => {
                                // Keep a 5-minute rolling window (~150 data points at 2s interval)
                                const next = [...prev, parsed]
                                return next.length > 150 ? next.slice(-150) : next
                            })
                        } catch {
                            // skip malformed
                        }
                    }
                }
            } catch (err) {
                if ((err as Error).name !== 'AbortError') {
                    console.error('Sandbox stats stream error:', err)
                }
            } finally {
                setIsStreaming(false)
                abortRef.current = null
            }
        })()
    }, [sessionId, isStreaming])

    const stop = useCallback(() => {
        abortRef.current?.abort()
    }, [])

    useEffect(() => {
        return () => {
            abortRef.current?.abort()
        }
    }, [])

    const latestStats = stats.length > 0 ? stats[stats.length - 1] : undefined

    return { stats, latestStats, isStreaming, start, stop }
}

// ─── WebSocket Hook ─────────────────────────────────────────────────

export function useSandboxShell(sessionId: string | undefined) {
    const [isConnected, setIsConnected] = useState(false)
    const wsRef = useRef<WebSocket | null>(null)

    const connect = useCallback(
        (onData: (data: string) => void, onClose?: () => void) => {
            if (!sessionId || wsRef.current) return

            const baseUrl = getApiBaseUrl()
            const wsProtocol = baseUrl.startsWith('https') ? 'wss' : 'ws'
            const wsUrl = `${wsProtocol}://${baseUrl.replace(/^https?:\/\//, '')}/v1/sandbox/${sessionId}/shell`

            const ws = new WebSocket(wsUrl)
            ws.binaryType = 'arraybuffer'
            wsRef.current = ws

            ws.onopen = () => {
                // Guard: only update state if this is still the active WebSocket.
                // A stale WebSocket (from React Strict Mode re-mount or session
                // change) could fire onopen after a new one has been created.
                if (wsRef.current === ws) {
                    setIsConnected(true)
                }
            }

            ws.onmessage = (event) => {
                if (wsRef.current !== ws) return
                if (event.data instanceof ArrayBuffer) {
                    const text = new TextDecoder().decode(event.data)
                    onData(text)
                } else {
                    onData(event.data as string)
                }
            }

            ws.onclose = () => {
                // Only clear state if this is still the active WebSocket.
                // Without this guard, a stale WebSocket's onclose (firing
                // asynchronously after disconnect()) would null out wsRef
                // that already points to the replacement WebSocket, breaking
                // all subsequent send() calls.
                if (wsRef.current === ws) {
                    setIsConnected(false)
                    wsRef.current = null
                }
                onClose?.()
            }

            ws.onerror = () => {
                ws.close()
            }
        },
        [sessionId]
    )

    const send = useCallback((data: string) => {
        if (wsRef.current?.readyState === WebSocket.OPEN) {
            wsRef.current.send(JSON.stringify({ type: 'input', data }))
        }
    }, [])

    const resize = useCallback((rows: number, cols: number) => {
        if (wsRef.current?.readyState === WebSocket.OPEN) {
            wsRef.current.send(JSON.stringify({ type: 'resize', rows, cols }))
        }
    }, [])

    const disconnect = useCallback(() => {
        const ws = wsRef.current
        wsRef.current = null
        setIsConnected(false)
        ws?.close()
    }, [])

    useEffect(() => {
        return () => {
            wsRef.current?.close()
        }
    }, [])

    return { connect, send, resize, disconnect, isConnected }
}
