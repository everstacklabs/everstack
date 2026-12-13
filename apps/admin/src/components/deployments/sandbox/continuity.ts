import type { SandboxInstance } from '@/server/sandbox'
import { sandboxPhase } from './lifecycle'
import { autoStopMinutes, bytesWords, exactTime, idleWords, sandboxRunCost, timeAgo } from './sandbox-model'

export function workspaceNeedsReview(instance: SandboxInstance) {
  const state = instance.continuity?.saveState
  return state === 'restore_failed' || state === 'unavailable' || state === 'unverified'
}

export function continuityFacts(instance: SandboxInstance, billed: boolean) {
  const phase = sandboxPhase(instance)
  const info = instance.continuity
  const previous = timeAgo(info?.lastVerifiedAt)
  const size = info?.savedBytes ? bytesWords(Number(info.savedBytes), true) : ''
  const cap = info?.limitBytes ? bytesWords(Number(info.limitBytes), true) : ''
  const storage = info?.scope !== 'workspace' ? 'Scope unavailable'
    : info.durableStorage || info.saveState === 'unavailable' ? '/workspace' : '/workspace on local disk'
  const scope = info?.scope === 'workspace'
    ? [storage, cap && `${cap} compressed limit`].filter(Boolean).join(' · ')
    : storage
  const reason = info?.stopReason === 'idle_timeout' ? 'Idle timeout'
    : info?.stopReason === 'requested' ? 'Stop requested'
    : info?.stopReason === 'app_policy' ? 'App policy' : 'Not recorded'
  const stopped = phase === 'sleeping' || phase === 'stopped' || phase === 'archived'
  const minutes = autoStopMinutes(instance)
  const action = {
    started: minutes ? `Sleep after ${idleWords(minutes)} idle` : 'Open shell',
    idle: minutes ? `Sleep after ${idleWords(minutes)} idle` : 'Open shell',
    archived: 'Restore',
    sleeping: 'Wake',
    stopped: 'Start',
    starting: 'Wait for the shell',
    stopping: 'Wait for sleep to finish',
    archiving: 'Wait for the archive',
    deleting: 'Deletion in progress',
    deleted: 'View activity',
    error: 'Review activity before recovery',
    unknown: 'Refresh the sandbox',
  }[phase]

  let save = previous ? `${previous} · previous run` : 'No verified save recorded'
  let next = action
  let alert = ''
  switch (info?.saveState) {
    case 'verified':
      save = [previous || 'Verified at save', size].filter(Boolean).join(' · ')
      break
    case 'local':
      alert = 'The only recorded copy is on local disk. It can be lost if that host is replaced.'
      break
    case 'too_large':
      alert = 'The workspace exceeded the sleep limit. The machine is still running.'
      next = 'Free space in /workspace and retry sleep'
      break
    case 'retrying':
      alert = 'Sleep is being retried. The latest workspace save has not been confirmed.'
      next = 'Check activity for the retry result'
      break
    case 'saving':
      next = 'Wait for save verification'
      break
    case 'restore_failed':
      alert = 'The saved workspace could not be restored. A new machine would start without those files.'
      next = 'Check recovery points or contact support'
      break
    case 'unavailable':
      alert = 'The gateway cannot access the saved workspace.'
      next = 'Check storage access before restarting'
      break
    case 'unverified':
      alert = 'The recorded save could not be verified.'
      next = 'Check recovery points or contact support'
      break
    default:
      if (stopped) alert = 'There is no confirmed copy of /workspace for this run.'
  }
  const cost = billed ? sandboxRunCost(instance) : undefined
  const billing = instance.billingEndedAt ? 'Compute stopped · finalizing'
    : instance.billingStartedAt ? 'Compute accruing'
    : stopped || phase === 'deleted' ? 'Compute stopped'
    : 'Compute window unavailable'
  const amount = cost ? `${cost.label} ${cost.value}` : ''
  return {
    scope, save, verifiedAt: exactTime(info?.lastVerifiedAt), reason: stopped || phase === 'stopping' || phase === 'error' ? reason : '',
    billing: billed ? [billing, amount].filter(Boolean).join(' · ') : '',
    next, alert, verified: info?.saveState === 'verified',
  }
}
