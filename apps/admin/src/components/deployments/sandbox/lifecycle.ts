import type { SandboxInstance } from '@/server/sandbox'

export function sandboxLifecycle(inst: SandboxInstance): string {
  return (
    inst.lifecycleState?.trim() ||
    (inst.status === 'running' ? 'running' : inst.status)
  )
}

export function isSandboxRunning(inst: SandboxInstance): boolean {
  const lifecycle = inst.lifecycleState?.trim()
  return lifecycle ? lifecycle === 'running' : inst.status === 'running'
}

export function isSandboxStopped(inst: SandboxInstance): boolean {
  return sandboxLifecycle(inst) === 'stopped'
}

export function isSandboxIntermediate(inst: SandboxInstance): boolean {
  return [
    'pending',
    'provisioning',
    'creating',
    'stopping',
    'restoring',
    'archiving',
    'deleting',
  ].includes(sandboxLifecycle(inst))
}

export function sandboxStatusLabel(inst: SandboxInstance): string {
  return sandboxLifecycle(inst)
}
