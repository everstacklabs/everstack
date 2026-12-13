import { describe, expect, it } from 'vitest'
import type { SandboxInstance } from '@/server/sandbox'
import { continuityFacts } from './continuity'

const facts = (fields: Partial<SandboxInstance>, billed = true) =>
  continuityFacts({ runtimeState: 'sleeping', ...fields } as SandboxInstance, billed)

describe('Sandbox recovery and compute', () => {
  it('uses the recorded reason, verified scope and settled amount', () => {
    const result = facts({
      continuity: {
        scope: 'workspace', saveState: 'verified', stopReason: 'idle_timeout', durableStorage: true,
        lastVerifiedAt: '2026-01-01T12:00:00Z', limitBytes: '1073741824', savedBytes: '2097152',
      },
      lastComputeCostUsd: 0.015604935,
    })
    expect(result.scope).toBe('/workspace · 1 GiB compressed limit')
    expect(result.save).toContain('2 MiB')
    expect(result.reason).toBe('Idle timeout')
    expect(result.next).toBe('Wake')
    expect(result.billing).toBe('Compute stopped · Last run $0.0156')
    expect(result.alert).toBe('')
  })

  it('distinguishes active, frozen, unmetered and idle billing', () => {
    const open = { runtimeState: 'idle', billingStartedAt: '2026-01-01T00:00:00Z', currentComputeCostUsd: 0.02 }
    expect(facts(open).billing).toBe('Compute accruing · This run $0.02')
    expect(facts({ ...open, billingEndedAt: '2026-01-01T01:00:00Z' }).billing).toBe('Compute stopped · finalizing · Last run $0.02')
    expect(facts(open, false).billing).toBe('')
    expect(facts({ runtimeState: 'started' }).billing).toBe('Compute window unavailable')
    expect(facts({ runtimeState: 'archived' }).next).toBe('Restore')
  })

  it('never infers a verified copy or cause from old timestamps', () => {
    const result = facts({ stoppedAt: '2026-01-01T00:00:00Z', autoStopInterval: 15 })
    expect(result.verified).toBe(false)
    expect(result.reason).toBe('Not recorded')
    expect(result.alert).toContain('no confirmed copy')
    expect(facts({ continuity: { saveState: 'local' } }).alert).toContain('local disk')
    expect(facts({ continuity: { saveState: 'unavailable' } }).alert).toContain('cannot access')
  })

  it('calls attention to a refused sleep and a corrupt archive', () => {
    expect(facts({ runtimeState: 'started', continuity: { saveState: 'too_large' } }).next).toContain('Free space')
    expect(facts({ runtimeState: 'error', continuity: { saveState: 'restore_failed' } }).next).toContain('support')
    expect(facts({ runtimeState: 'stopping', continuity: { saveState: 'retrying' } }).alert).toContain('retried')
  })
})
