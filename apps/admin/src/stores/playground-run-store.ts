import { create } from 'zustand'
import { useSearch } from '@tanstack/react-router'
import { useMemo } from 'react'
import {
    deltaText,
    streamChatCompletion,
    type PlaygroundMessage,
} from '@/server/playground'
import {
    usePlaygroundStore,
    type PlaygroundVariant,
} from '@/stores/playground-store'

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

// AbortControllers are intentionally kept outside the reactive store: they are
// imperative handles, not render state.
const controllers = new Map<string, AbortController>()

/** Composer messages that are worth sending (non-empty). */
function runnableMessages(): PlaygroundMessage[] {
    return usePlaygroundStore
        .getState()
        .messages.filter((m) => m.text.trim())
        .map((m) => ({ role: m.role, text: m.text }))
}

interface PlaygroundRunStore {
    runs: Record<string, VariantRunState>
    runVariant: (
        variant: PlaygroundVariant,
        metadata: Record<string, string>,
    ) => Promise<void>
    runAll: (metadata: Record<string, string>) => Promise<void>
    stop: (variantId: string) => void
    stopAll: () => void
    clear: () => void
}

/**
 * Drives one streaming chat completion per playground variant, all in
 * parallel, each independently abortable. Lives in a store (not a component
 * hook) so both the playground page and the topbar controls share one set of
 * runs.
 */
export const usePlaygroundRunStore = create<PlaygroundRunStore>((set, get) => ({
    runs: {},

    runVariant: async (variant, metadata) => {
        if (!variant.model.trim()) return
        const messages = runnableMessages()

        controllers.get(variant.id)?.abort()
        const ctrl = new AbortController()
        controllers.set(variant.id, ctrl)

        const startedAt = performance.now()
        let ttftMs: number | undefined
        set((s) => ({ runs: { ...s.runs, [variant.id]: { status: 'running', text: '' } } }))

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
                set((s) => {
                    const prev = s.runs[variant.id] ?? IDLE
                    return {
                        runs: {
                            ...s.runs,
                            [variant.id]: {
                                ...prev,
                                text: prev.text + piece,
                                traceId: prev.traceId ?? (traceId || undefined),
                                ttftMs,
                            },
                        },
                    }
                })
            }
            set((s) => ({
                runs: {
                    ...s.runs,
                    [variant.id]: {
                        ...(s.runs[variant.id] ?? IDLE),
                        status: 'done',
                        durationMs: Math.round(performance.now() - startedAt),
                    },
                },
            }))
        } catch (e) {
            const aborted = (e as { name?: string })?.name === 'AbortError'
            set((s) => ({
                runs: {
                    ...s.runs,
                    [variant.id]: {
                        ...(s.runs[variant.id] ?? IDLE),
                        status: aborted ? 'aborted' : 'error',
                        error: aborted ? undefined : ((e as Error)?.message ?? String(e)),
                        durationMs: Math.round(performance.now() - startedAt),
                    },
                },
            }))
        } finally {
            if (controllers.get(variant.id) === ctrl) {
                controllers.delete(variant.id)
            }
        }
    },

    runAll: async (metadata) => {
        const { variants } = usePlaygroundStore.getState()
        await Promise.allSettled(
            variants
                .filter((v) => v.model.trim())
                .map((v) => get().runVariant(v, metadata)),
        )
    },

    stop: (variantId) => {
        controllers.get(variantId)?.abort()
    },

    stopAll: () => {
        for (const ctrl of controllers.values()) ctrl.abort()
    },

    clear: () => {
        get().stopAll()
        set({ runs: {} })
    },
}))

/** True while any variant is mid-stream. */
export function useAnyRunning(): boolean {
    return usePlaygroundRunStore((s) =>
        Object.values(s.runs).some((r) => r.status === 'running'),
    )
}

/**
 * Whether the composer is in a runnable state: at least one variant has a
 * model, at least one user message has content, and nothing is streaming.
 */
export function usePlaygroundCanRun(): boolean {
    const hasModel = usePlaygroundStore((s) => s.variants.some((v) => v.model.trim()))
    const hasUser = usePlaygroundStore((s) =>
        s.messages.some((m) => m.role === 'user' && m.text.trim()),
    )
    const anyRunning = useAnyRunning()
    return hasModel && hasUser && !anyRunning
}

/**
 * Metadata tagged onto every playground completion so the resulting trace is
 * recognisable in /observability/traces and linkable back to its origin.
 * Reads the route search params, so it works from both the page and the topbar.
 */
export function usePlaygroundMetadata(): Record<string, string> {
    const search = useSearch({ strict: false }) as {
        fromTrace?: string
        fromSpan?: string
    }
    return useMemo(() => {
        const metadata: Record<string, string> = { 'everstack.source': 'playground' }
        if (search.fromTrace) metadata['compare_with'] = search.fromTrace
        if (search.fromSpan) metadata['parent_observation_id'] = search.fromSpan
        return metadata
    }, [search.fromTrace, search.fromSpan])
}
