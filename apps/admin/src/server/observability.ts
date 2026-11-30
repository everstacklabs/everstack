import { createServerTransport } from '@/server'
import { createClientFor, create } from '@everstack/client'
import { getApiBaseUrl } from '@/lib/api-url'
import { ObservabilityService } from '@everstack/proto/everstack/traces/v1/observability_service_pb'
import type {
  GetMetricsDashboardRequest,
  GetMetricsDashboardResponse,
  GetMetricsTimeSeriesRequest,
  GetMetricsTimeSeriesResponse,
  ListTraceSessionsRequest,
  ListTraceSessionsResponse,
  GetTraceSessionRequest,
  GetTraceSessionResponse,
  ListTraceUsersRequest,
  ListTraceUsersResponse,
  GetTraceUserRequest,
  GetTraceUserResponse,
  GetMetricsBreakdownResponse,
  GetMetricsTableResponse,
  MetricsDashboard,
  MetricsTimeSeries,
  TraceSession,
  TraceUser,
} from '@everstack/proto/everstack/traces/v1/observability_pb'
import {
  GetMetricsDashboardRequestSchema,
  GetMetricsTimeSeriesRequestSchema,
  GetMetricsBreakdownRequestSchema,
  GetMetricsTableRequestSchema,
  ListTraceSessionsRequestSchema,
  GetTraceSessionRequestSchema,
  ListTraceUsersRequestSchema,
  GetTraceUserRequestSchema,
  GetOutcomeDashboardRequestSchema,
  GetOutcomeTimeSeriesRequestSchema,
  ListCustomDashboardsRequestSchema,
  GetCustomDashboardRequestSchema,
  CreateCustomDashboardRequestSchema,
  UpdateCustomDashboardRequestSchema,
  DeleteCustomDashboardRequestSchema,
  type CustomDashboard,
  type DashboardWidget,
} from '@everstack/proto/everstack/traces/v1/observability_pb'
function timestampFromDate(date: Date) {
  const ms = date.getTime()
  return {
    seconds: BigInt(Math.floor(ms / 1000)),
    nanos: (ms % 1000) * 1_000_000,
  }
}

const env = ((typeof import.meta !== 'undefined'
  ? (import.meta as unknown as { env?: Record<string, string | undefined> }).env
  : undefined) ?? {}) as Record<string, string | undefined>

const baseUrl = getApiBaseUrl()
const connectBase = (env.VITE_CONNECT_BASE_PATH as string | undefined) ?? ''

const transport = createServerTransport(undefined, {
  baseUrl: `${baseUrl}${connectBase}`,
  interceptors: [],
})
const observabilityClient = createClientFor(ObservabilityService)(transport)

// ─── Metrics Dashboard ──────────────────────────────────────────────

export type MetricsFilter = {
  startTime?: Date
  endTime?: Date
  models?: string[]
  providers?: string[]
  environments?: string[]
  /** Request kinds (gateway, agent, workflow, sandbox, llm, other); empty means all. */
  kinds?: string[]
}

export async function getMetricsDashboard(
  filter: MetricsFilter,
  compare = false,
): Promise<GetMetricsDashboardResponse> {
  const req: GetMetricsDashboardRequest = create(
    GetMetricsDashboardRequestSchema,
    {
      filter: {
        startTime: filter.startTime
          ? timestampFromDate(filter.startTime)
          : undefined,
        endTime: filter.endTime ? timestampFromDate(filter.endTime) : undefined,
        models: filter.models ?? [],
        providers: filter.providers ?? [],
        environments: filter.environments ?? [],
        kinds: filter.kinds ?? [],
      },
      compare,
    },
  )
  return observabilityClient.getMetricsDashboard(req)
}

// ─── Metrics Time Series ────────────────────────────────────────────

export type TimeSeriesParams = {
  filter: MetricsFilter
  metric?: string
  groupBy?: string
  granularity?: string
  compare?: boolean
  /** Groups returned as their own series when grouped (server default 8, max 25). */
  limit?: number
}

export async function getMetricsTimeSeries(
  params: TimeSeriesParams,
): Promise<GetMetricsTimeSeriesResponse> {
  const req: GetMetricsTimeSeriesRequest = create(
    GetMetricsTimeSeriesRequestSchema,
    {
      filter: {
        startTime: params.filter.startTime
          ? timestampFromDate(params.filter.startTime)
          : undefined,
        endTime: params.filter.endTime
          ? timestampFromDate(params.filter.endTime)
          : undefined,
        models: params.filter.models ?? [],
        providers: params.filter.providers ?? [],
        environments: params.filter.environments ?? [],
        kinds: params.filter.kinds ?? [],
      },
      metric: params.metric ?? 'request_count',
      groupBy: params.groupBy ?? '',
      granularity: params.granularity ?? 'hour',
      compare: params.compare ?? false,
      limit: params.limit ?? 0,
    },
  )
  return observabilityClient.getMetricsTimeSeries(req)
}

// ─── Metrics Breakdown ─────────────────────────────────────────────

export type MetricsBreakdownParams = {
  filter: MetricsFilter
  metric: string
  groupBy: string
  limit?: number
  compare?: boolean
}

export async function getMetricsBreakdown(
  params: MetricsBreakdownParams,
): Promise<GetMetricsBreakdownResponse> {
  const req = create(GetMetricsBreakdownRequestSchema, {
    filter: {
      startTime: params.filter.startTime
        ? timestampFromDate(params.filter.startTime)
        : undefined,
      endTime: params.filter.endTime
        ? timestampFromDate(params.filter.endTime)
        : undefined,
      models: params.filter.models ?? [],
      providers: params.filter.providers ?? [],
      environments: params.filter.environments ?? [],
      kinds: params.filter.kinds ?? [],
    },
    metric: params.metric,
    groupBy: params.groupBy,
    limit: params.limit ?? 5,
    compare: params.compare ?? false,
  })
  return observabilityClient.getMetricsBreakdown(req)
}

// ─── Metrics Table ─────────────────────────────────────────────────

export type MetricsTableParams = {
  filter: MetricsFilter
  groupBy: string
  /** 1 to 10 metrics, each valid for groupBy. */
  metrics: string[]
  sortBy?: string
  ascending?: boolean
  limit?: number
  compare?: boolean
}

export async function getMetricsTable(
  params: MetricsTableParams,
): Promise<GetMetricsTableResponse> {
  const req = create(GetMetricsTableRequestSchema, {
    filter: {
      startTime: params.filter.startTime
        ? timestampFromDate(params.filter.startTime)
        : undefined,
      endTime: params.filter.endTime
        ? timestampFromDate(params.filter.endTime)
        : undefined,
      models: params.filter.models ?? [],
      providers: params.filter.providers ?? [],
      environments: params.filter.environments ?? [],
      kinds: params.filter.kinds ?? [],
    },
    groupBy: params.groupBy,
    metrics: params.metrics,
    sortBy: params.sortBy ?? '',
    ascending: params.ascending ?? false,
    limit: params.limit ?? 10,
    compare: params.compare ?? false,
  })
  return observabilityClient.getMetricsTable(req)
}

// ─── Sessions ───────────────────────────────────────────────────────

export type ListSessionsParams = {
  userId?: string
  search?: string
  limit?: number
  offset?: number
  orderBy?: string
  startTime?: Date
  endTime?: Date
}

export async function listTraceSessions(
  params: ListSessionsParams = {},
): Promise<ListTraceSessionsResponse> {
  const req: ListTraceSessionsRequest = create(ListTraceSessionsRequestSchema, {
    filter: {
      startTime: params.startTime
        ? timestampFromDate(params.startTime)
        : undefined,
      endTime: params.endTime ? timestampFromDate(params.endTime) : undefined,
    },
    userId: params.userId,
    search: params.search,
    limit: params.limit ?? 50,
    offset: params.offset ?? 0,
    orderBy: params.orderBy ?? '',
  })
  return observabilityClient.listTraceSessions(req)
}

export async function getTraceSession(
  sessionId: string,
): Promise<GetTraceSessionResponse> {
  const req: GetTraceSessionRequest = create(GetTraceSessionRequestSchema, {
    sessionId,
  })
  return observabilityClient.getTraceSession(req)
}

// ─── Users ──────────────────────────────────────────────────────────

export type ListUsersParams = {
  search?: string
  limit?: number
  offset?: number
  orderBy?: string
  startTime?: Date
  endTime?: Date
}

export async function listTraceUsers(
  params: ListUsersParams = {},
): Promise<ListTraceUsersResponse> {
  const req: ListTraceUsersRequest = create(ListTraceUsersRequestSchema, {
    filter: {
      startTime: params.startTime
        ? timestampFromDate(params.startTime)
        : undefined,
      endTime: params.endTime ? timestampFromDate(params.endTime) : undefined,
    },
    search: params.search,
    limit: params.limit ?? 50,
    offset: params.offset ?? 0,
    orderBy: params.orderBy ?? '',
  })
  return observabilityClient.listTraceUsers(req)
}

export async function getTraceUser(
  userId: string,
): Promise<GetTraceUserResponse> {
  const req: GetTraceUserRequest = create(GetTraceUserRequestSchema, { userId })
  return observabilityClient.getTraceUser(req)
}

// ─── Outcome Dashboard ───────────────────────────────────────────────

export type OutcomeDashboardParams = {
  filter: MetricsFilter
  agentId?: string
  groupBy?: string[]
}

export async function getOutcomeDashboard(params: OutcomeDashboardParams) {
  const req = create(GetOutcomeDashboardRequestSchema, {
    filter: {
      startTime: params.filter.startTime
        ? timestampFromDate(params.filter.startTime)
        : undefined,
      endTime: params.filter.endTime
        ? timestampFromDate(params.filter.endTime)
        : undefined,
    },
    agentId: params.agentId ?? '',
    groupBy: params.groupBy ?? [],
  })
  return observabilityClient.getOutcomeDashboard(req)
}

export type OutcomeTimeSeriesParams = {
  filter: MetricsFilter
  scoreName: string
  aggregation?: string
  granularity?: string
  agentId?: string
}

export async function getOutcomeTimeSeries(params: OutcomeTimeSeriesParams) {
  const req = create(GetOutcomeTimeSeriesRequestSchema, {
    filter: {
      startTime: params.filter.startTime
        ? timestampFromDate(params.filter.startTime)
        : undefined,
      endTime: params.filter.endTime
        ? timestampFromDate(params.filter.endTime)
        : undefined,
    },
    scoreName: params.scoreName,
    aggregation: params.aggregation ?? 'avg',
    granularity: params.granularity ?? 'hour',
    agentId: params.agentId ?? '',
  })
  return observabilityClient.getOutcomeTimeSeries(req)
}

// ─── Custom dashboards ───────────────────────────────────────────────

/** A DashboardWidget as plain data, every field set. */
export type DashboardWidgetInit = Omit<DashboardWidget, '$typeName' | '$unknown'>

export type CustomDashboardList = {
  dashboards: CustomDashboard[]
  /**
   * Whether the caller's plan lets it create and change dashboards. The
   * server decides; the console's own edition check is wrong on Cloud.
   */
  canCreate: boolean
}

export async function listCustomDashboards(): Promise<CustomDashboardList> {
  const resp = await observabilityClient.listCustomDashboards(
    create(ListCustomDashboardsRequestSchema, {}),
  )
  return { dashboards: resp.dashboards, canCreate: resp.canCreate }
}

export async function getCustomDashboard(id: string): Promise<CustomDashboard | undefined> {
  const resp = await observabilityClient.getCustomDashboard(
    create(GetCustomDashboardRequestSchema, { id }),
  )
  return resp.dashboard
}

export type CreateCustomDashboardParams = {
  name: string
  description?: string
  widgets?: DashboardWidgetInit[]
  shared?: boolean
}

export async function createCustomDashboard(
  params: CreateCustomDashboardParams,
): Promise<CustomDashboard | undefined> {
  const resp = await observabilityClient.createCustomDashboard(
    create(CreateCustomDashboardRequestSchema, {
      name: params.name,
      description: params.description ?? '',
      widgets: params.widgets ?? [],
      shared: params.shared ?? false,
    }),
  )
  return resp.dashboard
}

/**
 * Only the fields present are sent. An absent widgets list leaves the
 * widgets alone, and an empty one removes them all, so a rename never
 * touches widgets and an unshare is exactly { id, shared: false }.
 */
export type UpdateCustomDashboardParams = {
  id: string
  name?: string
  description?: string
  widgets?: DashboardWidgetInit[]
  shared?: boolean
}

export async function updateCustomDashboard(
  params: UpdateCustomDashboardParams,
): Promise<CustomDashboard | undefined> {
  const resp = await observabilityClient.updateCustomDashboard(
    create(UpdateCustomDashboardRequestSchema, {
      id: params.id,
      ...(params.name !== undefined ? { name: params.name } : {}),
      ...(params.description !== undefined ? { description: params.description } : {}),
      ...(params.shared !== undefined ? { shared: params.shared } : {}),
      ...(params.widgets !== undefined ? { widgets: { widgets: params.widgets } } : {}),
    }),
  )
  return resp.dashboard
}

export async function deleteCustomDashboard(id: string): Promise<void> {
  await observabilityClient.deleteCustomDashboard(create(DeleteCustomDashboardRequestSchema, { id }))
}

export type { MetricsDashboard, MetricsTimeSeries, TraceSession, TraceUser, CustomDashboard, DashboardWidget }
