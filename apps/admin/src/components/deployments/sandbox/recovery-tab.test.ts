import { describe, expect, it } from 'vitest'
import { operationFinished, operationMessage, recoveryAvailable } from './recovery-tab'
import type { BackupSettings } from '@/server/sandbox'

describe('operationFinished', () => {
    it.each(['queued', 'capturing', 'pending', 'provisioning', 'creating', 'reviving', undefined])(
        'keeps polling while %s',
        (state) => expect(operationFinished(state)).toBe(false),
    )

    it.each(['completed', 'failed', 'error', 'terminated', 'running', 'sleeping', 'stopped', 'archived'])(
        'stops polling once %s',
        (state) => expect(operationFinished(state)).toBe(true),
    )
})

describe('operationMessage', () => {
    it('never shows raw states or error codes', () => {
        for (const state of ['queued', 'capturing', 'completed', 'failed', 'sleeping', 'terminated', 'provisioning']) {
            for (const kind of ['capture', 'fork', 'restore']) {
                const text = operationMessage({ state, kind, errorCode: 'capture_failed' })
                expect(text).not.toContain('capture_failed')
                expect(text).not.toMatch(new RegExp(`^${state}$`))
            }
        }
    })

    it('tells a failed capture apart from a failed fork', () => {
        expect(operationMessage({ state: 'failed', kind: 'capture' })).toMatch(/recovery point/)
        expect(operationMessage({ state: 'failed', kind: 'fork' })).toMatch(/new sandbox/)
    })
})

describe('recoveryAvailable', () => {
    const base = { shadowBilling: true } as BackupSettings
    it('hides recovery until settings arrive', () => expect(recoveryAvailable(undefined)).toBe(false))
    it('hides recovery when the server can neither capture nor restore', () =>
        expect(recoveryAvailable({ ...base, captureEnabled: false, restoreEnabled: false })).toBe(false))
    it('shows recovery when only restore works', () =>
        expect(recoveryAvailable({ ...base, captureEnabled: false, restoreEnabled: true })).toBe(true))
    it('shows recovery when capture works', () =>
        expect(recoveryAvailable({ ...base, captureEnabled: true })).toBe(true))
})
