import { describe, expect, it, vi } from 'vitest'
import { abortableSleep, pollExecCommand, type ExecPollRound } from './exec-poll'

const instant = () => Promise.resolve()
const round = (running: boolean, output = ''): ExecPollRound => ({ running, output })

describe('pollExecCommand', () => {
    it('stops once the command finishes', async () => {
        const read = vi.fn()
            .mockResolvedValueOnce(round(true, 'a'))
            .mockResolvedValueOnce(round(false, 'ab'))
        const onUpdate = vi.fn()
        const result = await pollExecCommand({ read, onUpdate, signal: new AbortController().signal, sleep: instant })
        expect(result).toBe('done')
        expect(read).toHaveBeenCalledTimes(2)
        expect(onUpdate).toHaveBeenLastCalledWith(round(false, 'ab'))
    })

    it('stops reading and updating once cancelled', async () => {
        const controller = new AbortController()
        const onUpdate = vi.fn()
        const read = vi.fn(async () => {
            controller.abort()
            return round(true)
        })
        const result = await pollExecCommand({ read, onUpdate, signal: controller.signal, sleep: instant })
        expect(result).toBe('cancelled')
        expect(read).toHaveBeenCalledTimes(1)
        expect(onUpdate).not.toHaveBeenCalled()
    })

    it('does not read at all when cancelled before the first round', async () => {
        const controller = new AbortController()
        controller.abort()
        const read = vi.fn()
        const result = await pollExecCommand({ read, onUpdate: vi.fn(), signal: controller.signal, sleep: instant })
        expect(result).toBe('cancelled')
        expect(read).not.toHaveBeenCalled()
    })

    it('gives up after consecutive failures instead of retrying silently', async () => {
        const read = vi.fn().mockRejectedValue(new Error('boom'))
        const result = await pollExecCommand({ read, onUpdate: vi.fn(), signal: new AbortController().signal, sleep: instant, maxFailures: 3 })
        expect(result).toBe('failed')
        expect(read).toHaveBeenCalledTimes(3)
    })

    it('a success resets the failure count', async () => {
        const read = vi.fn()
            .mockRejectedValueOnce(new Error('x'))
            .mockResolvedValueOnce(round(true))
            .mockRejectedValueOnce(new Error('x'))
            .mockResolvedValueOnce(round(false))
        const result = await pollExecCommand({ read, onUpdate: vi.fn(), signal: new AbortController().signal, sleep: instant, maxFailures: 2 })
        expect(result).toBe('done')
    })

    it('times out after the round limit', async () => {
        const read = vi.fn().mockResolvedValue(round(true))
        const result = await pollExecCommand({ read, onUpdate: vi.fn(), signal: new AbortController().signal, sleep: instant, maxRounds: 4 })
        expect(result).toBe('timeout')
        expect(read).toHaveBeenCalledTimes(4)
    })
})

describe('abortableSleep', () => {
    it('resolves early when aborted', async () => {
        vi.useFakeTimers()
        try {
            const controller = new AbortController()
            const done = vi.fn()
            const sleeping = abortableSleep(60_000, controller.signal).then(done)
            controller.abort()
            await sleeping
            expect(done).toHaveBeenCalled()
            expect(vi.getTimerCount()).toBe(0)
        } finally {
            vi.useRealTimers()
        }
    })
})
