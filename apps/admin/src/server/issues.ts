import { createServerTransport } from '@/server'
import { createClientFor, create } from '@everstack/client'
import { getApiBaseUrl } from '@/lib/api-url'
import { IssuesService } from '@everstack/proto/everstack/issues/v1/issues_service_pb'
import type {
  ListIssuesResponse,
  GetIssueResponse,
  UpdateIssueStatusResponse,
  AddIssueLabelResponse,
  RemoveIssueLabelResponse,
  ListIssueLabelsResponse,
  TimelineEntry,
  IssueStatus,
  IssueSort,
  IssueCategory,
  GetGitHubIssueAccessResponse,
  ListGitHubIssueRepositoriesResponse,
  PreviewGitHubIssueResponse,
  LinkGitHubIssueResponse,
  GitHubLink,
  Diagnosis,
} from '@everstack/proto/everstack/issues/v1/issues_pb'
import {
  ListIssuesRequestSchema,
  GetIssueRequestSchema,
  UpdateIssueStatusRequestSchema,
  AddIssueLabelRequestSchema,
  RemoveIssueLabelRequestSchema,
  ListIssueLabelsRequestSchema,
  AddIssueCommentRequestSchema,
  UpdateIssueCommentRequestSchema,
  DeleteIssueCommentRequestSchema,
  GetGitHubIssueAccessRequestSchema,
  ListGitHubIssueRepositoriesRequestSchema,
  PreviewGitHubIssueRequestSchema,
  CreateGitHubIssueRequestSchema,
  LinkGitHubIssueRequestSchema,
  UnlinkGitHubIssueRequestSchema,
  ExplainIssueRequestSchema,
} from '@everstack/proto/everstack/issues/v1/issues_pb'

const env = ((typeof import.meta !== 'undefined'
  ? (import.meta as unknown as { env?: Record<string, string | undefined> }).env
  : undefined) ?? {}) as Record<string, string | undefined>

function timestampFromDate(date: Date) {
  const ms = date.getTime()
  return {
    seconds: BigInt(Math.floor(ms / 1000)),
    nanos: (ms % 1000) * 1_000_000,
  }
}

const baseUrl = getApiBaseUrl()
const connectBase = (env.VITE_CONNECT_BASE_PATH as string | undefined) ?? ''

const transport = createServerTransport(undefined, {
  baseUrl: `${baseUrl}${connectBase}`,
  interceptors: [],
})
const issuesClient = createClientFor(IssuesService)(transport)

export interface ListIssuesParams {
  from?: Date
  to?: Date
  statusFilter?: IssueStatus
  query?: string
  limit?: number
  offset?: number
  sort?: IssueSort
  categories?: IssueCategory[]
  providers?: string[]
  environments?: string[]
  /** An email or "unassigned"; resolve "me" before calling. */
  assignee?: string
  onlyNew?: boolean
  onlySpiking?: boolean
  /** Only SDK-captured errors (the Connect SDK sheet's check). */
  sdkOnly?: boolean
  /** Issues with any of these labels. */
  labels?: string[]
}

export async function listIssues(params: ListIssuesParams = {}): Promise<ListIssuesResponse> {
  const req = create(ListIssuesRequestSchema, {
    from: params.from ? timestampFromDate(params.from) : undefined,
    to: params.to ? timestampFromDate(params.to) : undefined,
    statusFilter: params.statusFilter,
    query: params.query ?? '',
    limit: params.limit ?? 100,
    offset: params.offset ?? 0,
    sort: params.sort,
    categories: params.categories ?? [],
    providers: params.providers ?? [],
    environments: params.environments ?? [],
    assignee: params.assignee ?? '',
    onlyNew: params.onlyNew ?? false,
    onlySpiking: params.onlySpiking ?? false,
    sdkOnly: params.sdkOnly ?? false,
    labels: params.labels ?? [],
  })
  return issuesClient.listIssues(req)
}

/** Leave `interval` empty to let the server pick the trend bucket for the window. */
export async function getIssue(
  fingerprint: string,
  params: { from?: Date; to?: Date; interval?: string } = {},
): Promise<GetIssueResponse> {
  const req = create(GetIssueRequestSchema, {
    fingerprint,
    from: params.from ? timestampFromDate(params.from) : undefined,
    to: params.to ? timestampFromDate(params.to) : undefined,
    interval: params.interval ?? '',
  })
  return issuesClient.getIssue(req)
}

/**
 * Asks for an AI explanation of an issue no rule matched. It runs one call
 * on the workspace's own model provider, so it is only ever sent on a click.
 * The window is the page's, so the server reads the same events.
 */
export async function explainIssue(
  fingerprint: string,
  params: { from?: Date; to?: Date } = {},
): Promise<Diagnosis | undefined> {
  const res = await issuesClient.explainIssue(
    create(ExplainIssueRequestSchema, {
      fingerprint,
      from: params.from ? timestampFromDate(params.from) : undefined,
      to: params.to ? timestampFromDate(params.to) : undefined,
    }),
  )
  return res.diagnosis
}

export type UpdateIssueStatusParams = {
  fingerprint: string
  /**
   * Omit for an assignment-only change: the server keeps the stored status,
   * so assigning a regressed issue keeps it regressed. REGRESSED is derived
   * and cannot be set.
   */
  status?: IssueStatus
  signature?: string
  title?: string
  /** Leave undefined to keep the assignee; "" unassigns. */
  assignee?: string
}

export async function updateIssueStatus(params: UpdateIssueStatusParams): Promise<UpdateIssueStatusResponse> {
  const req = create(UpdateIssueStatusRequestSchema, {
    fingerprint: params.fingerprint,
    status: params.status,
    signature: params.signature ?? '',
    title: params.title ?? '',
    // undefined = leave unchanged; a string (incl. "") sets/clears the assignee.
    assignee: params.assignee,
  })
  return issuesClient.updateIssueStatus(req)
}

export type IssueLabelParams = { fingerprint: string; label: string }

export async function addIssueLabel(p: IssueLabelParams): Promise<AddIssueLabelResponse> {
  return issuesClient.addIssueLabel(
    create(AddIssueLabelRequestSchema, { fingerprint: p.fingerprint, label: p.label }),
  )
}

export async function removeIssueLabel(p: IssueLabelParams): Promise<RemoveIssueLabelResponse> {
  return issuesClient.removeIssueLabel(
    create(RemoveIssueLabelRequestSchema, { fingerprint: p.fingerprint, label: p.label }),
  )
}

export async function listIssueLabels(): Promise<ListIssueLabelsResponse> {
  return issuesClient.listIssueLabels(create(ListIssueLabelsRequestSchema, {}))
}

/** Posts a comment. The server names the author from the session. */
export async function addIssueComment(p: { fingerprint: string; body: string }): Promise<TimelineEntry | undefined> {
  const res = await issuesClient.addIssueComment(create(AddIssueCommentRequestSchema, { fingerprint: p.fingerprint, body: p.body }))
  return res.entry
}

export async function updateIssueComment(p: { id: string; body: string }): Promise<TimelineEntry | undefined> {
  const res = await issuesClient.updateIssueComment(create(UpdateIssueCommentRequestSchema, { id: p.id, body: p.body }))
  return res.entry
}

export async function deleteIssueComment(p: { id: string }): Promise<TimelineEntry | undefined> {
  const res = await issuesClient.deleteIssueComment(create(DeleteIssueCommentRequestSchema, { id: p.id }))
  return res.entry
}

// ─── GitHub issues ───────────────────────────────────────────────────

/** Whether the workspace's GitHub installations can create issues. `refresh` re-reads GitHub. */
export async function getGitHubIssueAccess(refresh = false): Promise<GetGitHubIssueAccessResponse> {
  return issuesClient.getGitHubIssueAccess(create(GetGitHubIssueAccessRequestSchema, { refresh }))
}

/** The repositories an installation has selected. */
export async function listGitHubIssueRepositories(installationId: bigint): Promise<ListGitHubIssueRepositoriesResponse> {
  return issuesClient.listGitHubIssueRepositories(create(ListGitHubIssueRepositoriesRequestSchema, { installationId }))
}

/** The server-built default title and body. */
export async function previewGitHubIssue(fingerprint: string): Promise<PreviewGitHubIssueResponse> {
  return issuesClient.previewGitHubIssue(create(PreviewGitHubIssueRequestSchema, { fingerprint }))
}

export type CreateGitHubIssueParams = {
  fingerprint: string
  installationId: bigint
  repository: string
  title: string
  body: string
  confirmPublic: boolean
}

export async function createGitHubIssue(p: CreateGitHubIssueParams): Promise<GitHubLink | undefined> {
  const res = await issuesClient.createGitHubIssue(create(CreateGitHubIssueRequestSchema, p))
  return res.link
}

export async function linkGitHubIssue(p: { fingerprint: string; url: string }): Promise<LinkGitHubIssueResponse> {
  return issuesClient.linkGitHubIssue(create(LinkGitHubIssueRequestSchema, p))
}

export async function unlinkGitHubIssue(p: { id: string }): Promise<void> {
  await issuesClient.unlinkGitHubIssue(create(UnlinkGitHubIssueRequestSchema, p))
}
