import { createServerTransport } from '@/server'
import { createClientFor, create, toJson, ValueSchema, timestampMs } from '@everstack/client'
import { getApiBaseUrl } from '@/lib/api-url'
import { FunctionsService } from '@everstack/proto/everstack/functions/v1/functions_service_pb'
import type {
    CreateFunctionRequest,
    CreateFunctionResponse,
    GetFunctionRequest,
    GetFunctionResponse,
    ListFunctionsRequest,
    ListFunctionsResponse,
    UpdateFunctionRequest,
    UpdateFunctionResponse,
    DeleteFunctionRequest,
    DeleteFunctionResponse,
    Function,
    WebhookConfig,
    ProxyConfig,
    IsolatedConfig,
    GetIsolationStatusRequest,
    GetIsolationStatusResponse,
    FunctionExecution as FunctionExecutionMessage,
} from '@everstack/proto/everstack/functions/v1/functions_pb'
import {
    CreateFunctionRequestSchema,
    GetFunctionRequestSchema,
    ListFunctionsRequestSchema,
    UpdateFunctionRequestSchema,
    DeleteFunctionRequestSchema,
    GetIsolationStatusRequestSchema,
    ExecutionMode,
    WebhookConfigSchema,
    ProxyConfigSchema,
    IsolatedConfigSchema,
    InvokeFunctionRequestSchema,
    ListFunctionExecutionsRequestSchema,
    GetFunctionExecutionRequestSchema,
} from '@everstack/proto/everstack/functions/v1/functions_pb'
export type JsonObject = { [k: string]: JsonValue }
export type JsonValue = number | string | boolean | null | JsonObject | JsonValue[]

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
const functionsClient = createClientFor(FunctionsService)(transport)

/**
 * A code function's runtime and network rule. `networkMode` is one of
 * "deny", "whitelist" or "allow"; the server validates it and requires hosts
 * for "whitelist". Left empty on update, the server keeps the stored rule.
 *
 * Max retries is not offered: the CLI and API still store it, but no
 * executor reads it (invoker.go only zeroes it), so the console neither
 * shows nor sends it and stored values are left alone.
 */
export type IsolatedParams = {
    runtime: string
    code: string
    packages?: string[]
    networkMode?: string
    allowedHosts?: string[]
}

export type CreateFunctionParams = {
    tenantId: string
    name: string
    description?: string
    mode: ExecutionMode
    parameters?: JsonObject
    webhook?: {
        url: string
        method: string
        headers?: { [key: string]: string }
        timeoutMs?: number
    }
    proxy?: {
        baseUrl: string
        path: string
        method: string
        queryMapping?: { [key: string]: string }
        headerMapping?: { [key: string]: string }
        bodyMapping?: { [key: string]: string }
        responseMapping?: { [key: string]: string }
    }
    isolated?: IsolatedParams
    timeoutMs?: number
    memoryMb?: number
}

export type UpdateFunctionParams = {
    tenantId: string
    id: string
    name?: string
    description?: string
    mode?: ExecutionMode
    parameters?: JsonObject
    webhook?: {
        url: string
        method: string
        headers?: { [key: string]: string }
        timeoutMs?: number
    }
    proxy?: {
        baseUrl: string
        path: string
        method: string
        queryMapping?: { [key: string]: string }
        headerMapping?: { [key: string]: string }
        bodyMapping?: { [key: string]: string }
        responseMapping?: { [key: string]: string }
    }
    isolated?: IsolatedParams
    timeoutMs?: number
    memoryMb?: number
    enabled?: boolean
}

export type ListFunctionsParams = {
    tenantId?: string
    mode?: ExecutionMode
    enabled?: boolean
    limit?: number
    offset?: number
}

export async function createFunction(params: CreateFunctionParams): Promise<CreateFunctionResponse> {
    const { tenantId, name, description, mode, parameters, webhook, proxy, isolated, timeoutMs, memoryMb } = params

    const req: CreateFunctionRequest = create(CreateFunctionRequestSchema, {
        tenantId,
        name,
        description,
        mode,
        parameters,
        timeoutMs,
        memoryMb,
    })

    // Add webhook config if provided
    if (webhook) {
        req.webhook = create(WebhookConfigSchema, {
            url: webhook.url,
            method: webhook.method,
            headers: webhook.headers ?? {},
            timeoutMs: webhook.timeoutMs ?? 30000,
        })
    }

    // Add proxy config if provided
    if (proxy) {
        req.proxy = create(ProxyConfigSchema, {
            baseUrl: proxy.baseUrl,
            path: proxy.path,
            method: proxy.method,
            queryMapping: proxy.queryMapping ?? {},
            headerMapping: proxy.headerMapping ?? {},
            bodyMapping: proxy.bodyMapping ?? {},
            responseMapping: proxy.responseMapping ?? {},
        })
    }

    // Add isolated config if provided
    if (isolated) {
        req.isolated = create(IsolatedConfigSchema, {
            runtime: isolated.runtime,
            code: isolated.code,
            packages: isolated.packages ?? [],
            networkMode: isolated.networkMode ?? '',
            allowedHosts: isolated.allowedHosts ?? [],
        })
    }

    return functionsClient.createFunction(req)
}

export async function getFunction(id: string, tenantId: string): Promise<GetFunctionResponse> {
    const req: GetFunctionRequest = create(GetFunctionRequestSchema, { tenantId, id })
    return functionsClient.getFunction(req)
}

export async function listFunctions(params: ListFunctionsParams = {}): Promise<ListFunctionsResponse> {
    const { tenantId, mode, enabled, limit, offset } = params
    const req: ListFunctionsRequest = create(ListFunctionsRequestSchema, {
        tenantId: tenantId ?? '',
        mode,
        enabled,
        limit,
        offset,
    })
    return functionsClient.listFunctions(req)
}

export async function updateFunction(params: UpdateFunctionParams): Promise<UpdateFunctionResponse> {
    const { tenantId, id, name, description, mode, parameters, webhook, proxy, isolated, timeoutMs, memoryMb, enabled } = params

    const req: UpdateFunctionRequest = create(UpdateFunctionRequestSchema, {
        tenantId,
        id,
        name,
        description,
        mode,
        parameters,
        timeoutMs,
        memoryMb,
        enabled,
    })

    // Add webhook config if provided
    if (webhook) {
        req.webhook = create(WebhookConfigSchema, {
            url: webhook.url,
            method: webhook.method,
            headers: webhook.headers ?? {},
            timeoutMs: webhook.timeoutMs ?? 30000,
        })
    }

    // Add proxy config if provided
    if (proxy) {
        req.proxy = create(ProxyConfigSchema, {
            baseUrl: proxy.baseUrl,
            path: proxy.path,
            method: proxy.method,
            queryMapping: proxy.queryMapping ?? {},
            headerMapping: proxy.headerMapping ?? {},
            bodyMapping: proxy.bodyMapping ?? {},
            responseMapping: proxy.responseMapping ?? {},
        })
    }

    // Add isolated config if provided
    if (isolated) {
        req.isolated = create(IsolatedConfigSchema, {
            runtime: isolated.runtime,
            code: isolated.code,
            packages: isolated.packages ?? [],
            networkMode: isolated.networkMode ?? '',
            allowedHosts: isolated.allowedHosts ?? [],
        })
    }

    return functionsClient.updateFunction(req)
}

export async function deleteFunction(id: string, tenantId: string): Promise<DeleteFunctionResponse> {
    const req: DeleteFunctionRequest = create(DeleteFunctionRequestSchema, { tenantId, id })
    return functionsClient.deleteFunction(req)
}

export async function getIsolationStatus(): Promise<GetIsolationStatusResponse> {
    const req: GetIsolationStatusRequest = create(GetIsolationStatusRequestSchema, {})
    return functionsClient.getIsolationStatus(req)
}

/** What a run returned, as plain JSON: `result` is what the agent gets back. */
export type InvokeResult = {
    executionId: string
    success: boolean
    result: unknown
    error: string
    errorType: string
    durationMs: number
}

/**
 * Calls the function for real (a webhook fires, code runs). The server
 * records it like any other run, with source "api". A refused call (switched
 * off, bad input, no executor) rejects with a ConnectError and never ran;
 * `success: false` means it ran and failed.
 */
export async function invokeFunction(id: string, input: JsonObject): Promise<InvokeResult> {
    const res = await functionsClient.invokeFunction(create(InvokeFunctionRequestSchema, { id, input }))
    return {
        executionId: res.executionId,
        success: res.success,
        result: res.result ? toJson(ValueSchema, res.result) : null,
        error: res.error,
        errorType: res.errorType,
        durationMs: Number(res.durationMs),
    }
}

/**
 * One recorded run. The list endpoint cuts previews and the error to 500
 * characters ("[truncated]"); the detail returns what was stored, which the
 * recorder already cut to 2,000 bytes of input and 4,000 of output with no
 * marker. Previews are customer data: render them masked.
 */
export type FunctionRun = {
    id: string
    functionId: string
    source: string
    startedAtMs: number
    durationMs: number
    success: boolean
    errorType: string
    errorMessage: string
    inputPreview: string
    outputPreview: string
}

function toRun(m: FunctionExecutionMessage): FunctionRun {
    return {
        id: m.id,
        functionId: m.functionId,
        source: m.source,
        startedAtMs: m.startedAt ? timestampMs(m.startedAt) : 0,
        durationMs: Number(m.durationMs),
        success: m.success,
        errorType: m.errorType,
        errorMessage: m.errorMessage,
        inputPreview: m.inputPreview,
        outputPreview: m.outputPreview,
    }
}

/** Newest first (the server orders by started_at desc). */
export async function listFunctionExecutions(functionId: string, pageSize: number): Promise<FunctionRun[]> {
    const res = await functionsClient.listFunctionExecutions(
        create(ListFunctionExecutionsRequestSchema, { functionId, pageSize }),
    )
    return res.executions.map(toRun)
}

export async function getFunctionExecution(id: string): Promise<FunctionRun> {
    return toRun(await functionsClient.getFunctionExecution(create(GetFunctionExecutionRequestSchema, { id })))
}

export { ExecutionMode }
export type { Function, WebhookConfig, ProxyConfig, IsolatedConfig, GetIsolationStatusResponse }
