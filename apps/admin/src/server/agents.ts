import { createServerTransport } from '@/server'
import { createClientFor, create } from '@everstack/client'
import { getApiBaseUrl } from '@/lib/api-url'
import { AgentsService } from '@everstack/proto/everstack/agents/v1/agents_service_pb'
import type {
    ListAgentsRequest,
    ListAgentsResponse,
    AgentDefinition,
    CreateAgentRequest,
    CreateAgentResponse,
    GetAgentRequest,
    GetAgentResponse,
    UpdateAgentRequest,
    UpdateAgentResponse,
    DeleteAgentRequest,
    DeleteAgentResponse,
    CreateSessionRequest,
    CreateSessionResponse,
    GetSessionRequest,
    GetSessionResponse,
    ListSessionsRequest,
    ListSessionsResponse,
    CancelSessionRequest,
    CancelSessionResponse,
    CompleteSessionResponse,
    SteerSessionRequest,
    SteerSessionResponse,
    SubmitReviewRequest,
    SubmitReviewResponse,
    GetReviewRequest,
    GetReviewResponse,
    ListReviewsRequest,
    ListReviewsResponse,
    AgentSession,
    AgentSessionTurn,
    ApprovalReview,
    PendingToolCall,
    ToolCallDecision,
    AgentEvent,
    ListAgentMemoriesRequest,
    ListAgentMemoriesResponse,
    CreateAgentMemoryRequest,
    CreateAgentMemoryResponse,
    DeleteAgentMemoryRequest,
    DeleteAgentMemoryResponse,
    UpdateAgentMemoryRequest,
    UpdateAgentMemoryResponse,
    DeactivateAgentMemoryRequest,
    DeactivateAgentMemoryResponse,
    AgentMemoryEntry,
} from '@everstack/proto/everstack/agents/v1/agents_pb'
import {
    ListAgentsRequestSchema,
    CreateAgentRequestSchema,
    GetAgentRequestSchema,
    UpdateAgentRequestSchema,
    DeleteAgentRequestSchema,
    CreateSessionRequestSchema,
    GetSessionRequestSchema,
    ListSessionsRequestSchema,
    CancelSessionRequestSchema,
    CompleteSessionRequestSchema,
    SteerSessionRequestSchema,
    SubmitReviewRequestSchema,
    GetReviewRequestSchema,
    ListReviewsRequestSchema,
    ListAgentMemoriesRequestSchema,
    CreateAgentMemoryRequestSchema,
    DeleteAgentMemoryRequestSchema,
    UpdateAgentMemoryRequestSchema,
    DeactivateAgentMemoryRequestSchema,
    SessionStatus,
    TurnStatus,
    ApprovalReviewStatus,
    ApprovalAction,
    AgentMode,
    TaskPermissionMode,
} from '@everstack/proto/everstack/agents/v1/agents_pb'
type JsonObject = { [k: string]: JsonValue }
type JsonValue = number | string | boolean | null | JsonObject | JsonValue[]

const env = (
    (typeof import.meta !== 'undefined'
        ? (import.meta as unknown as { env?: Record<string, string | undefined> }).env
        : undefined) ?? {}
) as Record<string, string | undefined>

const baseUrl = getApiBaseUrl()
const connectBase = (env.VITE_CONNECT_BASE_PATH as string | undefined) ?? ''

const transport = createServerTransport(undefined, {
    baseUrl: `${baseUrl}${connectBase}`,
    interceptors: [],
})
const agentsClient = createClientFor(AgentsService)(transport)

// ─── Agent CRUD ──────────────────────────────────────────────────────

export type CreateAgentParams = {
    tenantId: string
    name: string
    model: string
    description?: string
    systemPrompt?: string
    tools?: string[]
    config?: JsonObject
    maxTurns?: number
    maxToolCallsPerTurn?: number
    mode?: AgentMode
    maxSteps?: number
    taskPermissionMode?: TaskPermissionMode
    hidden?: boolean
    color?: string
    workingDirectory?: string
    mentionAlias?: string
}

export async function createAgent(params: CreateAgentParams): Promise<CreateAgentResponse> {
    const mode = params.mode ?? AgentMode.PRIMARY
    const taskPermissionMode = params.taskPermissionMode ?? TaskPermissionMode.ASK
    const req: CreateAgentRequest = create(CreateAgentRequestSchema, {
        tenantId: params.tenantId,
        name: params.name,
        model: params.model,
        description: params.description,
        systemPrompt: params.systemPrompt,
        tools: params.tools ?? [],
        config: params.config,
        maxTurns: params.maxTurns,
        maxToolCallsPerTurn: params.maxToolCallsPerTurn,
        mode,
        maxSteps: params.maxSteps,
        taskPermissionMode,
        hidden: params.hidden,
        color: params.color,
        workingDirectory: params.workingDirectory,
        mentionAlias: params.mentionAlias,
        executionPolicy: {
            taskPermissionMode,
            maxSteps: params.maxSteps,
            workingDirectory: params.workingDirectory,
        },
    })
    return agentsClient.createAgent(req)
}

export async function getAgent(id: string, tenantId: string): Promise<GetAgentResponse> {
    const req: GetAgentRequest = create(GetAgentRequestSchema, { tenantId, id })
    return agentsClient.getAgent(req)
}

export type ListAgentsParams = {
    tenantId?: string
    enabled?: boolean
    limit?: number
    offset?: number
    includeHidden?: boolean
    mode?: AgentMode
}

export async function listAgents(params: ListAgentsParams = {}): Promise<ListAgentsResponse> {
    const { tenantId, enabled, limit, offset, includeHidden, mode } = params
    const req: ListAgentsRequest = create(ListAgentsRequestSchema, {
        tenantId: tenantId ?? '',
        enabled,
        limit,
        offset,
        includeHidden: includeHidden ?? false,
        mode: mode ?? AgentMode.UNSPECIFIED,
    })
    return agentsClient.listAgents(req)
}

export type UpdateAgentParams = {
    tenantId: string
    id: string
    name?: string
    description?: string
    model?: string
    systemPrompt?: string
    tools?: string[]
    config?: JsonObject
    maxTurns?: number
    maxToolCallsPerTurn?: number
    enabled?: boolean
    mode?: AgentMode
    maxSteps?: number
    taskPermissionMode?: TaskPermissionMode
    hidden?: boolean
    color?: string
    workingDirectory?: string
    mentionAlias?: string
}

export async function updateAgent(params: UpdateAgentParams): Promise<UpdateAgentResponse> {
    const executionPolicy = params.taskPermissionMode !== undefined || params.maxSteps !== undefined || params.workingDirectory !== undefined
        ? {
            taskPermissionMode: params.taskPermissionMode ?? TaskPermissionMode.UNSPECIFIED,
            maxSteps: params.maxSteps,
            workingDirectory: params.workingDirectory,
        }
        : undefined

    const req: UpdateAgentRequest = create(UpdateAgentRequestSchema, {
        tenantId: params.tenantId,
        id: params.id,
        name: params.name,
        description: params.description,
        model: params.model,
        systemPrompt: params.systemPrompt,
        tools: params.tools ?? [],
        config: params.config,
        maxTurns: params.maxTurns,
        maxToolCallsPerTurn: params.maxToolCallsPerTurn,
        enabled: params.enabled,
        mode: params.mode,
        maxSteps: params.maxSteps,
        taskPermissionMode: params.taskPermissionMode,
        hidden: params.hidden,
        color: params.color,
        workingDirectory: params.workingDirectory,
        mentionAlias: params.mentionAlias,
        executionPolicy,
    })
    return agentsClient.updateAgent(req)
}

export async function deleteAgent(id: string, tenantId: string): Promise<DeleteAgentResponse> {
    const req: DeleteAgentRequest = create(DeleteAgentRequestSchema, { tenantId, id })
    return agentsClient.deleteAgent(req)
}

// ─── Session Management ──────────────────────────────────────────────

export type CreateSessionParams = {
    tenantId: string
    agentId: string
    metadata?: JsonObject
}

export async function createSession(params: CreateSessionParams): Promise<CreateSessionResponse> {
    const req: CreateSessionRequest = create(CreateSessionRequestSchema, {
        tenantId: params.tenantId,
        agentId: params.agentId,
        metadata: params.metadata,
    })
    return agentsClient.createSession(req)
}

export async function getSession(id: string, tenantId: string): Promise<GetSessionResponse> {
    const req: GetSessionRequest = create(GetSessionRequestSchema, { tenantId, id })
    return agentsClient.getSession(req)
}

export type ListSessionsParams = {
    tenantId?: string
    agentId?: string
    trooperId?: string
    status?: SessionStatus
    limit?: number
    offset?: number
}

export async function listSessions(params: ListSessionsParams = {}): Promise<ListSessionsResponse> {
    const req: ListSessionsRequest = create(ListSessionsRequestSchema, {
        tenantId: params.tenantId ?? '',
        agentId: params.agentId,
        trooperId: params.trooperId,
        status: params.status,
        limit: params.limit,
        offset: params.offset,
    })
    return agentsClient.listSessions(req)
}

export async function cancelSession(sessionId: string, tenantId: string): Promise<CancelSessionResponse> {
    const req: CancelSessionRequest = create(CancelSessionRequestSchema, { tenantId, sessionId })
    return agentsClient.cancelSession(req)
}

export async function completeSession(sessionId: string, tenantId: string): Promise<CompleteSessionResponse> {
    const req = create(CompleteSessionRequestSchema, { tenantId, sessionId })
    return agentsClient.completeSession(req)
}

export type SteerSessionParams = {
    tenantId: string
    sessionId: string
    role: string
    content: string
}

export async function steerSession(params: SteerSessionParams): Promise<SteerSessionResponse> {
    const req: SteerSessionRequest = create(SteerSessionRequestSchema, {
        tenantId: params.tenantId,
        sessionId: params.sessionId,
        role: params.role,
        content: params.content,
    })
    return agentsClient.steerSession(req)
}

// ─── HITL Approval Reviews ──────────────────────────────────────────

export type SubmitReviewParams = {
    tenantId: string
    reviewId: string
    action: ApprovalAction
    decisions?: ToolCallDecision[]
    reason?: string
    resolvedBy?: string
}

export async function submitReview(params: SubmitReviewParams): Promise<SubmitReviewResponse> {
    const req: SubmitReviewRequest = create(SubmitReviewRequestSchema, {
        tenantId: params.tenantId,
        reviewId: params.reviewId,
        action: params.action,
        decisions: params.decisions ?? [],
        reason: params.reason ?? '',
        resolvedBy: params.resolvedBy ?? '',
    })
    return agentsClient.submitReview(req)
}

export async function getReview(reviewId: string, tenantId: string): Promise<GetReviewResponse> {
    const req: GetReviewRequest = create(GetReviewRequestSchema, { tenantId, reviewId })
    return agentsClient.getReview(req)
}

export type ListReviewsParams = {
    tenantId?: string
    sessionId?: string
    status?: ApprovalReviewStatus
    limit?: number
    offset?: number
}

export async function listReviews(params: ListReviewsParams = {}): Promise<ListReviewsResponse> {
    const req: ListReviewsRequest = create(ListReviewsRequestSchema, {
        tenantId: params.tenantId ?? '',
        sessionId: params.sessionId,
        status: params.status,
        limit: params.limit,
        offset: params.offset,
    })
    return agentsClient.listReviews(req)
}

// ─── Agent Memory ────────────────────────────────────────────────────

export type ListAgentMemoriesParams = {
    tenantId?: string
    agentId: string
    memoryType?: string
    scope?: string
    activeOnly?: boolean
    limit?: number
    offset?: number
}

export async function listAgentMemories(params: ListAgentMemoriesParams): Promise<ListAgentMemoriesResponse> {
    const req: ListAgentMemoriesRequest = create(ListAgentMemoriesRequestSchema, {
        tenantId: params.tenantId ?? '',
        agentId: params.agentId,
        memoryType: params.memoryType,
        scope: params.scope,
        activeOnly: params.activeOnly,
        limit: params.limit,
        offset: params.offset,
    })
    return agentsClient.listAgentMemories(req)
}

export type CreateAgentMemoryParams = {
    tenantId?: string
    agentId: string
    memoryType: string
    content: string
    factKey?: string
    confidence?: number
    scope?: string
}

export async function createAgentMemory(params: CreateAgentMemoryParams): Promise<CreateAgentMemoryResponse> {
    const req: CreateAgentMemoryRequest = create(CreateAgentMemoryRequestSchema, {
        tenantId: params.tenantId ?? '',
        agentId: params.agentId,
        memoryType: params.memoryType,
        content: params.content,
        factKey: params.factKey,
        confidence: params.confidence ?? 1.0,
        scope: params.scope ?? 'agent',
    })
    return agentsClient.createAgentMemory(req)
}

export type UpdateAgentMemoryParams = {
    tenantId?: string
    memoryId: string
    content: string
    factKey?: string
    confidence?: number
}

export async function updateAgentMemory(params: UpdateAgentMemoryParams): Promise<UpdateAgentMemoryResponse> {
    const req: UpdateAgentMemoryRequest = create(UpdateAgentMemoryRequestSchema, {
        tenantId: params.tenantId ?? '',
        memoryId: params.memoryId,
        content: params.content,
        factKey: params.factKey,
        confidence: params.confidence ?? 1.0,
    })
    return agentsClient.updateAgentMemory(req)
}

export type DeactivateAgentMemoryParams = {
    tenantId?: string
    memoryId: string
}

export async function deactivateAgentMemory(params: DeactivateAgentMemoryParams): Promise<DeactivateAgentMemoryResponse> {
    const req: DeactivateAgentMemoryRequest = create(DeactivateAgentMemoryRequestSchema, {
        tenantId: params.tenantId ?? '',
        memoryId: params.memoryId,
    })
    return agentsClient.deactivateAgentMemory(req)
}

export type DeleteAgentMemoryParams = {
    tenantId?: string
    memoryId: string
}

export async function deleteAgentMemory(params: DeleteAgentMemoryParams): Promise<DeleteAgentMemoryResponse> {
    const req: DeleteAgentMemoryRequest = create(DeleteAgentMemoryRequestSchema, {
        tenantId: params.tenantId ?? '',
        memoryId: params.memoryId,
    })
    return agentsClient.deleteAgentMemory(req)
}

// ─── Agent Capabilities ──────────────────────────────────────────────

export interface AgentCapabilities {
    web_search_available: boolean
}

export async function getAgentCapabilities(): Promise<AgentCapabilities> {
    const response = await fetch(`${baseUrl}/v1/agents/capabilities`)
    if (!response.ok) {
        return { web_search_available: false }
    }
    return response.json()
}

export { SessionStatus, TurnStatus, ApprovalReviewStatus, ApprovalAction, AgentMode, TaskPermissionMode }
export type {
    AgentDefinition,
    AgentSession,
    AgentSessionTurn,
    ApprovalReview,
    PendingToolCall,
    ToolCallDecision,
    AgentEvent,
    AgentMemoryEntry,
}
