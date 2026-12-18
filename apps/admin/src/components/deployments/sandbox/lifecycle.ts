import type { SandboxInstance } from '@/server/sandbox'

export type SandboxPhase =
  | 'starting'
  | 'started'
  | 'idle'
  | 'stopping'
  | 'sleeping'
  | 'stopped'
  | 'archiving'
  | 'archived'
  | 'error'
  | 'deleting'
  | 'deleted'
  | 'unknown'

const PHASE_BY_STATE: Record<string, SandboxPhase> = {
  pending: 'starting',
  provisioning: 'starting',
  repo_provisioning: 'starting',
  creating: 'starting',
  reviving: 'starting',
  restoring: 'starting',
  starting: 'starting',
  running: 'started',
  started: 'started',
  idle: 'idle',
  stopping: 'stopping',
  sleeping: 'sleeping',
  stopped: 'stopped',
  archiving: 'archiving',
  archived: 'archived',
  failed: 'error',
  error: 'error',
  terminating: 'deleting',
  deleting: 'deleting',
  destroying: 'deleting',
  terminated: 'deleted',
  deleted: 'deleted',
  destroyed: 'deleted',
}

function normalize(value?: string): string {
  return value?.trim().toLowerCase().replace(/^sandbox_status_/, '') ?? ''
}

/** Resolve one observed phase for the table, details, polling and actions.
 * The legacy gateway collapses sleeping into stopped. Only use its desired
 * state to disambiguate a completed stop, never a pending transition. */
export function sandboxPhase(inst: SandboxInstance): SandboxPhase {
  const observed = normalize(inst.runtimeState)
  const lifecycle = normalize(inst.lifecycleState)
  const state = normalize(inst.state)
  const status = normalize(inst.status)
  const current = observed || lifecycle || state || status
  if (!observed) {
    if (current === 'stopped' && (state === 'sleeping' || status === 'sleeping' || normalize(inst.desiredState) === 'sleeping')) {
      return 'sleeping'
    }
    if ((current === 'running' || current === 'started') && (state === 'idle' || status === 'idle')) return 'idle'
  }
  return Object.hasOwn(PHASE_BY_STATE, current) ? PHASE_BY_STATE[current] : 'unknown'
}

export function phaseIsRunning(phase: SandboxPhase): boolean {
  return phase === 'started' || phase === 'idle'
}

export function phaseIsStopped(phase: SandboxPhase): boolean {
  return phase === 'stopped' || phase === 'sleeping'
}

export function phaseIsBusy(phase: SandboxPhase): phase is 'starting' | 'stopping' | 'archiving' | 'deleting' {
  return phase === 'starting' || phase === 'stopping' || phase === 'archiving' || phase === 'deleting'
}

export const isSandboxRunning = (inst: SandboxInstance) => phaseIsRunning(sandboxPhase(inst))
export const isSandboxStopped = (inst: SandboxInstance) => phaseIsStopped(sandboxPhase(inst))
export const isSandboxError = (inst: SandboxInstance) => sandboxPhase(inst) === 'error'
export const isSandboxIntermediate = (inst: SandboxInstance) => phaseIsBusy(sandboxPhase(inst))
export const sandboxStatusLabel = sandboxPhase
