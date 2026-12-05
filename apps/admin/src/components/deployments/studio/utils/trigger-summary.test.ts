import { describe, expect, it } from 'vitest'
import { describeTriggerSchedule } from './trigger-summary'

describe('describeTriggerSchedule', () => {
    it('shows cron with timezone', () => {
        expect(describeTriggerSchedule({ triggerType: 'cron', cronExpression: '*/2 * * * *', cronTimezone: 'UTC' })).toBe('*/2 * * * * (UTC)')
    })
    it('shows cron without timezone', () => {
        expect(describeTriggerSchedule({ triggerType: 'cron', cronExpression: '0 9 * * *', cronTimezone: '' })).toBe('0 9 * * *')
    })
    it('falls back when cron is empty', () => {
        expect(describeTriggerSchedule({ triggerType: 'cron', cronExpression: ' ' })).toBe('Schedule')
    })
    it('labels webhook and event triggers', () => {
        expect(describeTriggerSchedule({ triggerType: 'webhook' })).toBe('Webhook')
        expect(describeTriggerSchedule({ triggerType: 'event', eventType: 'session.end' })).toBe('Event: session.end')
        expect(describeTriggerSchedule({ triggerType: 'event' })).toBe('Event')
    })
    it('passes through unknown types', () => {
        expect(describeTriggerSchedule({ triggerType: 'custom' })).toBe('custom')
        expect(describeTriggerSchedule({ triggerType: '' })).toBe('Trigger')
    })
})
