import { useCallback, useRef, useState } from 'react'
import {
    deltaText,
    streamChatCompletion,
    type PlaygroundMessage,
} from '@/server/playground'
import type { PlaygroundVariant } from '@/stores/playground-store'

export type VariantRunStatus = 'idle' | 'running' | 'done' | 'error' | 'aborted'

export type VariantRunState = {
    status: VariantRunStatus
    text: string
    error?: string
    traceId?: string
    /** Time to first token, ms. */
    ttftMs?: number
    /** Total wall-clock duration, ms. */
    durationMs?: number
}

const IDLE: VariantRunState = { status: 'idle', text: '' }

/**
 * Drives one streaming chat completion per playground variant, all in
 * parallel, each independently abortable. Run state lives here (component
 * scope); composer config lives in the persisted playground store.
 */
export function usePlaygroundRun() {
    const [runs, setRuns] = useState<Record<string, VariantRunState>>({})
    const controllers = useRef<Map<string, AbortController>>(new Map())

    const runVariant = useCallback(
        async (
            variant: PlaygroundVariant,
            messages: PlaygroundMessage[],
            metadata: Record<string, string>,
        ) => {
            controllers.current.get(variant.id)?.abort()
            const ctrl = new AbortController()
            controllers.current.set(variant.id, ctrl)

            const startedAt = performance.now()
            let ttftMs: number | undefined
            setRuns((r) => ({ ...r, [variant.id]: { status: 'running', text: '' } }))

            try {
                for await (const chunk of streamChatCompletion(
                    {
                        model: variant.model,
                        messages,
                        temperature: variant.temperature,
                        maxTokens: variant.maxTokens,
                        topP: variant.topP,
                        metadata,
                    },
                    { signal: ctrl.signal },
                )) {
                    const piece = deltaText(chunk)
                    const traceId = (chunk as { id?: string }).id
                    if (piece && ttftMs === undefined) {
                        ttftMs = Math.round(performance.now() - startedAt)
                    }
                    setRuns((r) => {
                        const prev = r[variant.id] ?? IDLE
                        return {
                            ...r,
                            [variant.id]: {
                                ...prev,
                                text: prev.text + piece,
                                traceId: prev.traceId ?? (traceId || undefined),
                                ttftMs,
                            },
                        }
                    })
                }
                setRuns((r) => ({
                    ...r,
                    [variant.id]: {
                        ...(r[variant.id] ?? IDLE),
                        status: 'done',
                        durationMs: Math.round(performance.now() - startedAt),
                    },
                }))
            } catch (e) {
                const aborted = (e as { name?: string })?.name === 'AbortError'
                setRuns((r) => ({
                    ...r,
                    [variant.id]: {
                        ...(r[variant.id] ?? IDLE),
                        status: aborted ? 'aborted' : 'error',
                        error: aborted ? undefined : ((e as Error)?.message ?? String(e)),
                        durationMs: Math.round(performance.now() - startedAt),
                    },
                }))
            } finally {
                if (controllers.current.get(variant.id) === ctrl) {
                    controllers.current.delete(variant.id)
                }
            }
        },
        [],
    )

    const runAll = useCallback(
        (
            variants: PlaygroundVariant[],
            messages: PlaygroundMessage[],
            metadata: Record<string, string>,
        ) =>
            Promise.allSettled(
                variants
                    .filter((v) => v.model.trim())
                    .map((v) => runVariant(v, messages, metadata)),
            ),
        [runVariant],
    )

    const stop = useCallback((variantId: string) => {
        controllers.current.get(variantId)?.abort()
    }, [])

    const stopAll = useCallback(() => {
        for (const ctrl of controllers.current.values()) ctrl.abort()
    }, [])

    const clear = useCallback(() => {
        stopAll()
        setRuns({})
    }, [stopAll])

    const anyRunning = Object.values(runs).some((s) => s.status === 'running')

    return { runs, runVariant, runAll, stop, stopAll, clear, anyRunning }
}
