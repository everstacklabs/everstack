import { sandboxRPC } from './sandbox'

export type Runner = 'python' | 'node'
export type SourceFile = { path: string; content: string }
export type ProjectDraft = { name: string; runner: Runner; testPath: string; files: SourceFile[] }
export type Project = ProjectDraft & { projectId: string; head: number; version: number; digest: string; savedAt: string }
export type ProjectSummary = Omit<Project, 'files'>
export type TaskSummary = {
  projectId: string
  taskId: string
  baseVersion: number
  status: 'running' | 'cancelling' | 'cancelled' | 'interrupted' | 'failed' | 'passed' | 'accepted'
  model?: string
  testOnly?: boolean
  createdAt: string
  finishedAt?: string
}
export type TaskEvent = { sequence: number; at: string; kind: string; message: string }
export type Attempt = {
  number: number
  outcome: string
  sandboxId?: string
  provider?: string
  output?: string
  firstCommandMs?: number
  workloadReadyMs?: number
  inputTokens?: number
  outputTokens?: number
  modelEstimateUsd?: number
  computeStatus: string
  settledComputeUsd?: number
  computeSeconds?: number
}
export type CodingTask = TaskSummary & {
  prompt?: string
  maxAttempts: number
  events: TaskEvent[]
  attempts: Attempt[]
  cursor: number
  canSteer?: boolean
  diff?: string
  proposedDigest?: string
  acceptedVersion?: number
}
export type Control = { action: 'steer'; message: string } | { action: 'cancel' } | { action: 'accept'; proposedDigest: string }
type TaskResponse = Omit<CodingTask, 'events' | 'attempts'> & { events?: TaskEvent[]; attempts?: Attempt[] }

function task(response: TaskResponse, previous?: CodingTask): CodingTask {
  const events = [...(previous?.events ?? []), ...(response.events ?? [])]
  if (events.length !== response.cursor || events.some((item, i) => item.sequence !== i + 1)) {
    throw new Error('Task history changed. Reload the task to reconnect.')
  }
  return { ...response, events, attempts: response.attempts ?? [] }
}

export const projects = {
  list: async (signal?: AbortSignal) =>
    (await sandboxRPC<object, { projects?: ProjectSummary[] }>('ListSandboxProjects', {}, undefined, signal)).projects ?? [],
  get: async (projectId: string, version?: number, signal?: AbortSignal) => {
    const p = await sandboxRPC<unknown, Project>('GetSandboxProject', { projectId, version }, undefined, signal)
    return { ...p, files: p.files.map((f) => ({ path: f.path, content: f.content ?? '' })) }
  },
  save: (draft: ProjectDraft, requestId: string, project?: Project) =>
    sandboxRPC<unknown, Project>('SaveSandboxProject', {
      name: draft.name, runner: draft.runner, testPath: draft.testPath, files: draft.files,
      projectId: project?.projectId, baseVersion: project?.head, requestId,
    }),
  delete: (projectId: string, head: number) => sandboxRPC<unknown, object>('DeleteSandboxProject', { projectId, head }),
  history: async (projectId: string, offset: number, signal?: AbortSignal) => {
    const data = await sandboxRPC<unknown, { tasks?: TaskSummary[]; hasMore?: boolean }>(
      'ListSandboxCodingTasks', { projectId, offset }, undefined, signal,
    )
    return { tasks: data.tasks ?? [], hasMore: !!data.hasMore }
  },
  start: async (projectId: string, baseVersion: number, model: string, prompt: string, maxAttempts: number, requestId: string) =>
    task(await sandboxRPC<unknown, TaskResponse>('StartSandboxCodingTask', { projectId, baseVersion, model, prompt, maxAttempts, requestId })),
  test: async (projectId: string, baseVersion: number, requestId: string) =>
    task(await sandboxRPC<unknown, TaskResponse>('StartSandboxCodingTask', { projectId, baseVersion, testOnly: true, requestId })),
  getTask: async (projectId: string, taskId: string, previous?: CodingTask, signal?: AbortSignal) => {
    const prior = previous?.taskId === taskId && previous.projectId === projectId ? previous : undefined
    const data = await sandboxRPC<unknown, TaskResponse>('GetSandboxCodingTask', {
      projectId, taskId, afterSequence: prior?.cursor,
    }, undefined, signal)
    return task(data, prior)
  },
  control: async (projectId: string, taskId: string, control: Control, requestId: string) =>
    task(await sandboxRPC<unknown, TaskResponse>('ControlSandboxCodingTask', { projectId, taskId, requestId, ...control })),
}
