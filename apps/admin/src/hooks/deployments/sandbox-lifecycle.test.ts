import { QueryClient } from '@tanstack/react-query'
import { describe, expect, it } from 'vitest'
import { isSandboxRunning, isSandboxStopped, sandboxPhase } from '@/components/deployments/sandbox/lifecycle'
import type { SandboxInstance } from '@/server/sandbox'
import { applyLifecycleEventToCache, SANDBOX_INSTANCES_KEY } from './use-sandbox'

const detail = ['sandbox-instance', 'a', 'box']
const list = [...SANDBOX_INSTANCES_KEY, 'a', null, null, null]
const other = [...SANDBOX_INSTANCES_KEY, 'other', null, null, null]
const idle = {
  id: 'box', sessionId: 'session', tenantId: 'a', backend: 'test', containerId: '',
  createdAt: '', expiresAt: '', image: '', status: 'running', state: 'started',
  runtimeState: 'idle', lifecycleState: 'running', desiredState: 'running', autoStopInterval: 15,
} satisfies SandboxInstance

describe('sandbox lifecycle stream', () => {
  it('keeps inventory and detail in sync, including a wake and a legacy event', () => {
    const client = new QueryClient()
    client.setQueryData(detail, idle)
    client.setQueryData(list, { instances: [idle], total: 1 })
    client.setQueryData(other, { instances: [idle], total: 1 })
    const check = (phase: string, running: boolean, stopped: boolean) => {
      const entry = client.getQueryData<{ instances: SandboxInstance[] }>(list)!.instances[0]
      expect(client.getQueryData(detail)).toEqual(entry)
      expect(sandboxPhase(entry)).toBe(phase)
      expect(isSandboxRunning(entry)).toBe(running)
      expect(isSandboxStopped(entry)).toBe(stopped)
      expect(entry.autoStopInterval).toBe(15)
    }
    const update = (lifecycle_state: string, status: string, runtime_state?: string) =>
      applyLifecycleEventToCache(client, 'a', { id: 'box', lifecycle_state, status, runtime_state })
    check('idle', true, false)
    update('stopping', 'pending', 'stopping')
    check('stopping', false, false)
    update('stopped', 'stopped', 'sleeping')
    check('sleeping', false, true)
    expect(client.getQueryState(detail)?.isInvalidated).toBe(true)
    update('restoring', 'pending', 'restoring')
    check('starting', false, false)
    update('running', 'running')
    check('started', true, false)
    update('stopped', 'stopped')
    check('stopped', false, true)
    update('new_state', 'stopped')
    check('unknown', false, false)
    expect(client.getQueryData(other)).toEqual({ instances: [idle], total: 1 })
    expect(client.getQueryState(other)?.isInvalidated).toBe(false)
    client.clear()
  })

  it('re-reads settled details even without a cached inventory', () => {
    const client = new QueryClient()
    client.setQueryData(detail, idle)
    applyLifecycleEventToCache(client, 'a', { id: 'box', lifecycle_state: 'stopping', status: 'pending' })
    expect(client.getQueryState(detail)?.isInvalidated).toBe(false)
    applyLifecycleEventToCache(client, 'a', { id: 'box', lifecycle_state: 'stopped', status: 'stopped', runtime_state: 'sleeping' })
    expect(client.getQueryState(detail)?.isInvalidated).toBe(true)
    expect(client.getQueryData(list)).toBeUndefined()
    client.clear()
  })

  it('refreshes an unseen sandbox without inserting an incomplete row', () => {
    const client = new QueryClient()
    client.setQueryData(list, { instances: [], total: 0 })
    applyLifecycleEventToCache(client, 'a', { id: 'new', lifecycle_state: 'running', status: 'running' })
    expect(client.getQueryData(list)).toEqual({ instances: [], total: 0 })
    expect(client.getQueryState(list)?.isInvalidated).toBe(true)
    client.clear()
  })
})
