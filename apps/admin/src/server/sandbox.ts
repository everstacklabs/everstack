import { getApiBaseUrl } from '@/lib/api-url'

const env = (
    (typeof import.meta !== 'undefined'
        ? (import.meta as unknown as { env?: Record<string, string | undefined> }).env
        : undefined) ?? {}
) as Record<string, string | undefined>

const baseUrl = getApiBaseUrl()
const connectBase = (env.VITE_CONNECT_BASE_PATH as string | undefined) ?? ''
const rpcBase = `${baseUrl}${connectBase}/everstack.agents.v1.AgentsService`

// ─── Types ──────────────────────────────────────────────────────────

export interface SandboxOverview {
    totalInstances: number
    runningInstances: number
    maxSandboxes: number
    backend: string
    maxCpu: number
    maxMemoryMb: number
    healthy: boolean
}

export interface SandboxInstance {
    id: string
    sessionId: string
    tenantId: string
    backend: string
    containerId: string
    image: string
    status: string
    config?: Record<string, unknown>
    createdAt: string
    expiresAt: string
}

export interface SandboxExecution {
    id: string
    sandboxId: string
    sessionId: string
    toolName: string
    toolCallId: string
    language: string
    command: string
    exitCode: number
    stdout: string
    stderr: string
    durationMs: number
    timedOut: boolean
    createdAt: string
}

export interface SandboxStats {
    cpuPercent: number
    memoryUsage: number
    memoryLimit: number
    memoryPercent: number
    networkRxBytes: number
    networkTxBytes: number
    blockRead: number
    blockWrite: number
    pids: number
    timestamp: string
}

// ─── snake_case → camelCase (for SSE endpoints that use Go JSON) ────

function snakeToCamelKey(key: string): string {
    return key.replace(/_([a-z])/g, (_, c) => c.toUpperCase())
}

export function snakeToCamel<T>(obj: unknown): T {
    if (Array.isArray(obj)) {
        return obj.map((item) => snakeToCamel(item)) as T
    }
    if (obj !== null && typeof obj === 'object') {
        const result: Record<string, unknown> = {}
        for (const [key, value] of Object.entries(obj as Record<string, unknown>)) {
            result[snakeToCamelKey(key)] = snakeToCamel(value)
        }
        return result as T
    }
    return obj as T
}

// ─── ConnectRPC JSON helper ─────────────────────────────────────────
// ConnectRPC unary calls use POST with JSON body to procedure paths.
// Response JSON uses camelCase (protobuf JSON mapping), no conversion needed.

async function connectRPC<TReq, TResp>(method: string, body: TReq): Promise<TResp> {
    const res = await fetch(`${rpcBase}/${method}`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify(body),
        credentials: 'include',
    })
    if (!res.ok) {
        const text = await res.text()
        throw new Error(`RPC error ${res.status}: ${text}`)
    }
    return res.json()
}

// ─── Zero-value defaults (proto3 omits zero fields) ─────────────────

function withOverviewDefaults(o: Partial<SandboxOverview> | undefined): SandboxOverview {
    return {
        totalInstances: o?.totalInstances ?? 0,
        runningInstances: o?.runningInstances ?? 0,
        maxSandboxes: o?.maxSandboxes ?? 0,
        backend: o?.backend ?? '',
        maxCpu: o?.maxCpu ?? 0,
        maxMemoryMb: o?.maxMemoryMb ?? 0,
        healthy: o?.healthy ?? false,
    }
}

// ─── API Functions ──────────────────────────────────────────────────

export async function getSandboxOverview(
    tenantId: string
): Promise<SandboxOverview> {
    const resp = await connectRPC<{ tenantId?: string }, { overview?: SandboxOverview }>(
        'GetSandboxOverview',
        { tenantId }
    )
    return withOverviewDefaults(resp.overview)
}

// Normalize proto enum status (e.g., "SANDBOX_STATUS_RUNNING") to lowercase (e.g., "running")
function normalizeStatus(status: string): string {
    if (status.startsWith('SANDBOX_STATUS_')) {
        return status.replace('SANDBOX_STATUS_', '').toLowerCase()
    }
    return status
}

export async function listSandboxInstances(
    tenantId: string,
    opts?: { status?: string; limit?: number; offset?: number }
): Promise<{ instances: SandboxInstance[]; total: number }> {
    const resp = await connectRPC<
        { tenantId?: string; status?: string; limit?: number; offset?: number },
        { instances?: SandboxInstance[]; total?: number }
    >('ListSandboxInstances', { tenantId, ...opts })
    // Normalize status from proto enum format
    const instances = (resp.instances ?? []).map((inst) => ({
        ...inst,
        status: normalizeStatus(inst.status),
    }))
    return {
        instances,
        total: resp.total ?? 0,
    }
}

export async function getSandboxInstance(
    tenantId: string,
    sandboxId: string
): Promise<SandboxInstance> {
    const resp = await connectRPC<
        { tenantId?: string; sandboxId?: string },
        { instance: SandboxInstance }
    >('GetSandboxInstance', { tenantId, sandboxId })
    return resp.instance
}

export async function destroySandbox(
    tenantId: string,
    sessionId: string
): Promise<{ success: boolean }> {
    return connectRPC<
        { tenantId?: string; sessionId?: string },
        { success: boolean }
    >('DestroySandbox', { tenantId, sessionId })
}

export async function listSandboxExecutions(
    tenantId: string,
    sandboxId: string,
    opts?: { limit?: number; offset?: number }
): Promise<{ executions: SandboxExecution[]; total: number }> {
    const resp = await connectRPC<
        { tenantId?: string; sandboxId?: string; limit?: number; offset?: number },
        { executions?: SandboxExecution[]; total?: number }
    >('ListSandboxExecutions', { tenantId, sandboxId, ...opts })
    return {
        executions: resp.executions ?? [],
        total: resp.total ?? 0,
    }
}

export async function getSandboxStats(
    tenantId: string,
    sessionId: string
): Promise<SandboxStats> {
    const resp = await connectRPC<
        { tenantId?: string; sessionId?: string },
        { stats: SandboxStats }
    >('GetSandboxStats', { tenantId, sessionId })
    return resp.stats
}

// ─── CreateSandbox (ConnectRPC) ──────────────────────────────────────

export interface CreateSandboxParams {
    tenantId?: string
    sessionId?: string
    image?: string
    cpuLimit?: number
    memoryMb?: number
    diskMb?: number
    timeoutSeconds?: number
    networkMode?: string
}

export interface CreateSandboxResponse {
    id: string
    sessionId: string
    tenantId: string
    containerId: string
    status: string
    backend: string
    image: string
    createdAt: string
    expiresAt: string
}

export async function createSandbox(params: CreateSandboxParams): Promise<CreateSandboxResponse> {
    return connectRPC<CreateSandboxParams, CreateSandboxResponse>('CreateSandbox', params)
}
