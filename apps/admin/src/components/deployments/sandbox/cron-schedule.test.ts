import { describe, expect, it } from 'vitest'
import { describeCron } from './cron-schedule'

describe('describeCron', () => {
    it.each([
        ['0 2 * * *', 'Daily at 02:00'],
        ['*/30 * * * *', 'Every 30 min'],
        ['* * * * *', 'Every minute'],
        ['0 * * * *', 'Every hour'],
        ['15 * * * *', 'Hourly at :15'],
        ['0 */6 * * *', 'Every 6 hours'],
        ['30 9 * * 1', 'Mondays at 09:30'],
        ['0 9 * * 1-5', 'Weekdays at 09:00'],
        ['0 0 1 * *', 'Monthly on the 1st at 00:00'],
        ['0 0 22 * *', 'Monthly on the 22nd at 00:00'],
        ['0 0 11 * *', 'Monthly on the 11th at 00:00'],
    ])('%s → %s', (expr, want) => {
        expect(describeCron(expr)).toBe(want)
    })

    it.each(['0 2 * 6 *', '0 2,14 * * *', '@daily', '1 2 3', '0 9 1 * 1'])('leaves %s to the raw expression', (expr) => {
        expect(describeCron(expr)).toBeNull()
    })
})
