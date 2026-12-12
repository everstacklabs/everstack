import { useMemo, useRef, useState } from 'react'
import { ui } from '@everstack/ui'
import { Button, Input } from '@everstack/ui/components'
import { Play, Square, Timer } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { replayMask } from '@/lib/replay-privacy'
import { scoreOutput, type ScoreMap } from '@/server/scoring'
import {
    executePlaygroundTask,
    isTaskRunnable,
    renderTaskMessages,
    taskReadinessError,
    usePlaygroundMetadata,
} from '@/stores/playground-run-store'
import { usePlaygroundStore, type PlaygroundVariant } from '@/stores/playground-store'

const { Badge } = ui

/** A recessed well for the rendered prompt and the output. */
const WELL = 'rounded-lg bg-[var(--es-control-bg)] px-2.5 py-2 shadow-[inset_0_0_0_0.5px_var(--es-edge)]'
const FIELD_LABEL = 'inline-flex items-center gap-1 text-xs text-brand-main-400'

type Status = 'idle' | 'running' | 'scoring' | 'done' | 'error'

/**
 * Live test for a single task: type a sample input, see the templated prompt,
 * run one generation, and get the output and scores at once: the "play"
 * half of the play area. Reuses the exact generation + scoring path the grid
 * uses (renderTaskMessages -> task executor -> ScoreOutput), so what you test
 * is what a full run produces.
 */
export function TaskTestPanel({ variant }: { variant: PlaygroundVariant }) {
    const firstRowInput = usePlaygroundStore((s) => s.rows[0]?.input ?? '')
    const scorerConfigIds = usePlaygroundStore((s) => s.scorerConfigIds)
    const metadata = usePlaygroundMetadata()

    const [input, setInput] = useState(firstRowInput)
    const [expected, setExpected] = useState('')
    const [status, setStatus] = useState<Status>('idle')
    const [output, setOutput] = useState('')
    const [scores, setScores] = useState<ScoreMap>({})
    const [error, setError] = useState<string>()
    const [ttftMs, setTtftMs] = useState<number>()
    const [durationMs, setDurationMs] = useState<number>()
    const ctrlRef = useRef<AbortController | null>(null)

    // Preview of the first user message with the sample input substituted.
    const rendered = useMemo(() => {
        const msgs = renderTaskMessages(variant, input, expected)
        return msgs.find((m) => m.role === 'user')?.text ?? msgs[0]?.text ?? ''
    }, [variant, input, expected])

    const running = status === 'running' || status === 'scoring'
    const readinessError = taskReadinessError(variant)
    const runnable = isTaskRunnable(variant)

    const run = async () => {
        if (!runnable) {
            setError(readinessError ?? 'This task is not runnable yet')
            setStatus('error')
            return
        }
        const messages = renderTaskMessages(variant, input, expected)
        if (!messages.length) return

        ctrlRef.current?.abort()
        const ctrl = new AbortController()
        ctrlRef.current = ctrl
        const startedAt = performance.now()
        let ttft: number | undefined
        setOutput('')
        setScores({})
        setError(undefined)
        setTtftMs(undefined)
        setDurationMs(undefined)
        setStatus('running')

        try {
            let acc = ''
            await executePlaygroundTask({
                variant,
                messages,
                metadata,
                signal: ctrl.signal,
                onChunk: (piece) => {
                    if (piece && ttft === undefined) {
                        ttft = Math.round(performance.now() - startedAt)
                        setTtftMs(ttft)
                    }
                    acc += piece
                    setOutput(acc)
                },
            })
            setDurationMs(Math.round(performance.now() - startedAt))

            if (scorerConfigIds.length) {
                setStatus('scoring')
                try {
                    const s = await scoreOutput({
                        input,
                        output: acc,
                        expectedOutput: expected || undefined,
                        scorerConfigIds,
                        signal: ctrl.signal,
                    })
                    setScores(s)
                } catch {
                    /* scoring failure must not mask a good generation */
                }
            }
            setStatus('done')
        } catch (e) {
            const aborted = (e as { name?: string })?.name === 'AbortError'
            if (!aborted) {
                setError((e as Error)?.message ?? String(e))
                setStatus('error')
            } else {
                setStatus('idle')
            }
        } finally {
            if (ctrlRef.current === ctrl) ctrlRef.current = null
        }
    }

    const scoreChips = Object.entries(scores).filter(
        ([k]) => !k.endsWith('_reason') && !k.endsWith('_error'),
    )

    return (
        <div className="flex flex-col gap-3">
            <div className="flex items-center justify-between">
                <span className="text-xs font-medium text-brand-main-300">Test run</span>
                {running ? (
                    <Button variant="destructive" className="h-7" onClick={() => ctrlRef.current?.abort()}>
                        <Square aria-hidden /> Stop
                    </Button>
                ) : (
                    // A disabled Button takes no pointer events, so its wrapper carries the reason.
                    <span className="inline-flex" title={readinessError ?? undefined}>
                        <Button variant="outline" className="h-7" onClick={() => void run()} disabled={!runnable}>
                            <Play aria-hidden /> Run row
                        </Button>
                    </span>
                )}
            </div>

            <label className="flex flex-col gap-1">
                <span className={FIELD_LABEL}>
                    Sample input
                    <span className="font-mono text-brand-main-300">{'{{input}}'}</span>
                </span>
                <Input
                    value={input}
                    onChange={(e) => setInput(e.target.value)}
                    placeholder="A sample input"
                    className="h-8 font-mono text-xs text-brand-main-50 md:text-xs"
                />
            </label>

            <label className="flex flex-col gap-1">
                <span className={FIELD_LABEL}>Expected (optional)</span>
                <Input
                    value={expected}
                    onChange={(e) => setExpected(e.target.value)}
                    placeholder="The output you expect"
                    className="h-8 font-mono text-xs text-brand-main-50 md:text-xs"
                />
            </label>

            {rendered && (
                <div className={cn(WELL, 'text-xs leading-relaxed text-brand-main-300')} {...replayMask}>
                    {rendered}
                </div>
            )}

            {(output || running || status === 'error') && (
                <div className="flex flex-col gap-1.5">
                    <span className={FIELD_LABEL}>Output</span>
                    {status === 'error' ? (
                        <div className="es-alert es-tone-bad rounded-lg px-2.5 py-2 text-xs text-danger" {...replayMask}>
                            {error}
                        </div>
                    ) : (
                        <div
                            className={cn(WELL, 'whitespace-pre-wrap break-words font-mono text-xs text-brand-main-50')}
                            {...replayMask}
                        >
                            {output}
                            {status === 'running' && (
                                <span aria-hidden className="ml-0.5 inline-block h-3.5 w-1.5 bg-brand-main-300 align-text-bottom" />
                            )}
                            {status === 'scoring' && (
                                <span className="mt-1 block font-sans text-[11px] text-brand-main-400">Scoring</span>
                            )}
                        </div>
                    )}
                    {(ttftMs !== undefined || durationMs !== undefined) && status !== 'error' && (
                        <div className="flex items-center gap-3 font-mono text-[11px] tabular-nums text-brand-main-400">
                            {ttftMs !== undefined && (
                                <span className="inline-flex items-center gap-1">
                                    <Timer className="size-3" aria-hidden />
                                    {ttftMs}ms
                                </span>
                            )}
                            {durationMs !== undefined && <span>{(durationMs / 1000).toFixed(2)}s</span>}
                        </div>
                    )}
                    {scoreChips.length > 0 && (
                        <div className="flex flex-wrap gap-1">
                            {scoreChips.map(([name, value]) => {
                                const pass = value === true || value === 1 || value === '1'
                                const fail = value === false || value === 0 || value === '0'
                                const label = typeof value === 'number' ? value.toFixed(2) : String(value)
                                return (
                                    <Badge
                                        key={name}
                                        variant="outline"
                                        className={
                                            pass
                                                ? 'border-success-border bg-success-surface text-[11px] text-success'
                                                : fail
                                                  ? 'border-danger-border bg-danger-surface text-[11px] text-danger'
                                                  : 'border-[var(--es-edge-strong)] text-[11px] text-brand-main-300'
                                        }
                                    >
                                        {name}: {label}
                                    </Badge>
                                )
                            })}
                        </div>
                    )}
                </div>
            )}
        </div>
    )
}
