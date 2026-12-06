// pollExecCommand follows an async exec command until it finishes, the
// caller cancels, or the status stops answering. Pure apart from the
// functions passed in, so the loop can be tested without timers or React.

export interface ExecPollRound {
    running: boolean
    exitCode?: number | string
    output: string
}

export type ExecPollResult = 'done' | 'cancelled' | 'failed' | 'timeout'

export interface ExecPollOptions {
    read: () => Promise<ExecPollRound>
    onUpdate: (round: ExecPollRound) => void
    signal: AbortSignal
    sleep?: (ms: number, signal: AbortSignal) => Promise<void>
    intervalMs?: number
    maxRounds?: number
    /** Consecutive failed reads before giving up. */
    maxFailures?: number
}

export function abortableSleep(ms: number, signal: AbortSignal): Promise<void> {
    return new Promise((resolve) => {
        if (signal.aborted) return resolve()
        const timer = setTimeout(resolve, ms)
        signal.addEventListener('abort', () => {
            clearTimeout(timer)
            resolve()
        }, { once: true })
    })
}

export async function pollExecCommand({
    read,
    onUpdate,
    signal,
    sleep = abortableSleep,
    intervalMs = 2000,
    maxRounds = 600,
    maxFailures = 5,
}: ExecPollOptions): Promise<ExecPollResult> {
    let failures = 0
    for (let i = 0; i < maxRounds; i++) {
        await sleep(intervalMs, signal)
        if (signal.aborted) return 'cancelled'
        try {
            const round = await read()
            if (signal.aborted) return 'cancelled'
            failures = 0
            onUpdate(round)
            if (!round.running) return 'done'
        } catch {
            if (signal.aborted) return 'cancelled'
            failures += 1
            if (failures >= maxFailures) return 'failed'
        }
    }
    return 'timeout'
}
