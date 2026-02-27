import { createServerTransport } from '@/server'
import { createClientFor, create } from '@everstack/client'
import { getApiBaseUrl } from '@/lib/api-url'
import { EvalService } from '@everstack/proto/everstack/datasets/v1/datasets_service_pb'
import type {
    CreateEvalRunRequest,
    CreateEvalRunResponse,
    GetEvalRunRequest,
    GetEvalRunResponse,
    ListEvalRunsRequest,
    ListEvalRunsResponse,
    CancelEvalRunRequest,
    CancelEvalRunResponse,
    DeleteEvalRunRequest,
    DeleteEvalRunResponse,
    RetryEvalRunRequest,
    RetryEvalRunResponse,
    GetEvalRunItemsRequest,
    GetEvalRunItemsResponse,
    GetEvalRunSummaryRequest,
    GetEvalRunSummaryResponse,
    CompareEvalRunsRequest,
    CompareEvalRunsResponse,
    EvalRun,
    EvalRunItem,
} from '@everstack/proto/everstack/datasets/v1/datasets_pb'
import {
    CreateEvalRunRequestSchema,
    GetEvalRunRequestSchema,
    ListEvalRunsRequestSchema,
    CancelEvalRunRequestSchema,
    DeleteEvalRunRequestSchema,
    RetryEvalRunRequestSchema,
    GetEvalRunItemsRequestSchema,
    GetEvalRunSummaryRequestSchema,
    CompareEvalRunsRequestSchema,
} from '@everstack/proto/everstack/datasets/v1/datasets_pb'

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
const evalClient = createClientFor(EvalService)(transport)

// ─── Eval Run CRUD ───────────────────────────────────────────────────

export type CreateEvalRunParams = {
    tenantId: string
    name: string
    datasetId: string
    description?: string
    evalTargetType: string
    evalTargetId?: string
    evalConfig?: JsonObject
    scorerConfigIds: string[]
}

export async function createEvalRun(params: CreateEvalRunParams): Promise<CreateEvalRunResponse> {
    const req: CreateEvalRunRequest = create(CreateEvalRunRequestSchema, {
        tenantId: params.tenantId,
        name: params.name,
        datasetId: params.datasetId,
        description: params.description,
        evalTargetType: params.evalTargetType,
        evalTargetId: params.evalTargetId,
        evalConfig: params.evalConfig,
        scorerConfigIds: params.scorerConfigIds,
    })
    return evalClient.createEvalRun(req)
}

export async function getEvalRun(id: string, tenantId: string): Promise<GetEvalRunResponse> {
    const req: GetEvalRunRequest = create(GetEvalRunRequestSchema, { tenantId, id })
    return evalClient.getEvalRun(req)
}

export type ListEvalRunsParams = {
    tenantId?: string
    datasetId?: string
    status?: string
    limit?: number
    offset?: number
}

export async function listEvalRuns(params: ListEvalRunsParams = {}): Promise<ListEvalRunsResponse> {
    const req: ListEvalRunsRequest = create(ListEvalRunsRequestSchema, {
        tenantId: params.tenantId ?? '',
        datasetId: params.datasetId,
        status: params.status,
        limit: params.limit,
        offset: params.offset,
    })
    return evalClient.listEvalRuns(req)
}

export async function cancelEvalRun(id: string, tenantId: string): Promise<CancelEvalRunResponse> {
    const req: CancelEvalRunRequest = create(CancelEvalRunRequestSchema, { tenantId, id })
    return evalClient.cancelEvalRun(req)
}

export async function deleteEvalRun(id: string, tenantId: string): Promise<DeleteEvalRunResponse> {
    const req: DeleteEvalRunRequest = create(DeleteEvalRunRequestSchema, { tenantId, id })
    return evalClient.deleteEvalRun(req)
}

export async function retryEvalRun(id: string, tenantId: string, retryAll: boolean): Promise<RetryEvalRunResponse> {
    const req: RetryEvalRunRequest = create(RetryEvalRunRequestSchema, { tenantId, id, retryAll })
    return evalClient.retryEvalRun(req)
}

// ─── Eval Run Items & Summary ────────────────────────────────────────

export type GetEvalRunItemsParams = {
    tenantId?: string
    runId: string
    limit?: number
    offset?: number
}

export async function getEvalRunItems(params: GetEvalRunItemsParams): Promise<GetEvalRunItemsResponse> {
    const req: GetEvalRunItemsRequest = create(GetEvalRunItemsRequestSchema, {
        tenantId: params.tenantId ?? '',
        evalRunId: params.runId,
        limit: params.limit,
        offset: params.offset,
    })
    return evalClient.getEvalRunItems(req)
}

export async function getEvalRunSummary(runId: string, tenantId: string): Promise<GetEvalRunSummaryResponse> {
    const req: GetEvalRunSummaryRequest = create(GetEvalRunSummaryRequestSchema, { tenantId, id: runId })
    return evalClient.getEvalRunSummary(req)
}

export type CompareEvalRunsParams = {
    tenantId?: string
    runIds: string[]
}

export async function compareEvalRuns(params: CompareEvalRunsParams): Promise<CompareEvalRunsResponse> {
    const req: CompareEvalRunsRequest = create(CompareEvalRunsRequestSchema, {
        tenantId: params.tenantId ?? '',
        evalRunIds: params.runIds,
    })
    return evalClient.compareEvalRuns(req)
}

export type { EvalRun, EvalRunItem }
