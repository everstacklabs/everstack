/** Minimal trigger shape used for display (a subset of the AgentTrigger proto). */
export interface TriggerLike {
    triggerType: string
    cronExpression?: string
    cronTimezone?: string
    eventType?: string
}

/** One-line description of when a trigger fires, e.g. "0 9 * * 1-5 (Europe/London)". */
export function describeTriggerSchedule(t: TriggerLike): string {
    switch (t.triggerType) {
        case 'cron': {
            const cron = t.cronExpression?.trim()
            if (!cron) return 'Schedule'
            const tz = t.cronTimezone?.trim()
            return tz ? `${cron} (${tz})` : cron
        }
        case 'webhook':
            return 'Webhook'
        case 'event':
            return t.eventType ? `Event: ${t.eventType}` : 'Event'
        default:
            return t.triggerType || 'Trigger'
    }
}
