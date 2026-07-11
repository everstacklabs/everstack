import { createFileRoute, Link } from '@tanstack/react-router'
import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { GitCompare, Plus } from 'lucide-react'
import { listGatewayModels } from '@/server/gateway'
import {
    MAX_VARIANTS,
    usePlaygroundStore,
} from '@/stores/playground-store'
import {
    usePlaygroundRunStore,
    usePlaygroundMetadata,
    usePlaygroundCanRun,
} from '@/stores/playground-run-store'
import { MessageComposer } from '@/components/playground/message-composer'
import { VariantColumn } from '@/components/playground/variant-column'
import { parseMessagesAttribute } from '@/components/playground/prefill'
import {
    AddToDatasetDialog,
    type AddToDatasetPayload,
} from '@/components/evaluations/add-to-dataset-dialog'

const { Card, Kbd } = ui

const playgroundSearchSchema = z.object({
    model: z.string().optional(),
    system: z.string().optional(),
    user: z.string().optional(),
    temperature: z.string().optional(),
    fromTrace: z.string().optional(),
    fromSpan: z.string().optional(),
})

export const Route = createFileRoute('/evaluations/playground')({
    component: EvaluationsPlaygroundPage,
    validateSearch: playgroundSearchSchema,
})

function EvaluationsPlaygroundPage() {
    const search = Route.useSearch()

    const variants = usePlaygroundStore((s) => s.variants)
    const addVariant = usePlaygroundStore((s) => s.addVariant)
    const removeVariant = usePlaygroundStore((s) => s.removeVariant)
    const updateVariant = usePlaygroundStore((s) => s.updateVariant)
    const loadConversation = usePlaygroundStore((s) => s.loadConversation)

    const runs = usePlaygroundRunStore((s) => s.runs)
    const runVariant = usePlaygroundRunStore((s) => s.runVariant)
    const runAll = usePlaygroundRunStore((s) => s.runAll)
    const stop = usePlaygroundRunStore((s) => s.stop)

    const metadata = usePlaygroundMetadata()
    const canRun = usePlaygroundCanRun()

    const [datasetPayload, setDatasetPayload] = useState<AddToDatasetPayload | null>(null)

    // Hydrate composer from URL params once (trace re-run / shared links).
    // After mount the store is the source of truth.
    const hydratedRef = useRef(false)
    useEffect(() => {
        if (hydratedRef.current) return
        hydratedRef.current = true
        const hasPrefill =
            search.model || search.system || search.user || search.temperature
        if (!hasPrefill) return
        const prefill = search.user ? parseMessagesAttribute(search.user) : []
        loadConversation({
            messages: [
                ...(search.system ? [{ role: 'system' as const, text: search.system }] : []),
                ...prefill.filter((m) => m.role !== 'system' || !search.system),
            ],
            model: search.model,
            temperature: search.temperature ? Number(search.temperature) : undefined,
        })
    }, [search, loadConversation])

    const { data: providerModels } = useQuery({
        queryKey: ['gateway-models'],
        queryFn: listGatewayModels,
        staleTime: 60_000,
    })
    const modelOptions = (providerModels ?? []).flatMap((p) =>
        p.models.map((m) => `@${p.provider}/${m}`),
    )

    // Cmd/Ctrl+Enter runs every variant. Controls live in the topbar, but the
    // shortcut stays bound to the page where the composer has focus.
    const canRunRef = useRef(canRun)
    canRunRef.current = canRun
    useEffect(() => {
        const onKeyDown = (e: KeyboardEvent) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') {
                e.preventDefault()
                if (canRunRef.current) void runAll(metadata)
            }
        }
        window.addEventListener('keydown', onKeyDown)
        return () => window.removeEventListener('keydown', onKeyDown)
    }, [runAll, metadata])

    // Trace ids of finished runs, in variant order, for compare links.
    const variantTraceIds = variants
        .map((v) => runs[v.id]?.traceId)
        .filter((id): id is string => Boolean(id))

    return (
        <div className="flex flex-col h-full w-full overflow-hidden p-4 gap-3">
            {search.fromTrace && (
                <div className="rounded border border-brand-secondary-500/30 bg-brand-secondary-500/5 px-3 py-2 text-xs text-white/80 light:text-black/80 flex items-center justify-between shrink-0">
                    <span>
                        Re-running from trace{' '}
                        <span className="font-mono text-brand-secondary-300">
                            {search.fromTrace.slice(0, 12)}…
                        </span>
                    </span>
                    <Link
                        to="/observability/traces/compare"
                        search={{
                            a: search.fromTrace,
                            ...(variantTraceIds[0] ? { b: variantTraceIds[0] } : {}),
                        }}
                        className="inline-flex items-center gap-1 text-brand-secondary-300 hover:text-brand-secondary-200"
                    >
                        <GitCompare className="h-3 w-3" />
                        Compare with original
                    </Link>
                </div>
            )}

            <div className="flex gap-3 flex-1 min-h-0">
                {/* Conversation composer */}
                <Card className="border-brand-main-500 bg-brand-main-900/40 w-[380px] shrink-0 overflow-hidden flex flex-col">
                    <div className="flex items-center justify-between px-3 py-2 border-b border-brand-main-700">
                        <span className="text-sm font-medium text-white light:text-brand-main-50">Conversation</span>
                        <span className="text-[10px] text-white/30 light:text-black/30 inline-flex items-center gap-1">
                            <Kbd>⌘</Kbd>
                            <Kbd>↵</Kbd>
                            <span className="ml-0.5">to run</span>
                        </span>
                    </div>
                    <div className="flex-1 overflow-auto p-3">
                        <MessageComposer />
                    </div>
                </Card>

                {/* Variant columns */}
                <div className="flex-1 flex gap-3 min-w-0 overflow-x-auto">
                    {variants.map((variant, index) => (
                        <VariantColumn
                            key={variant.id}
                            index={index}
                            variant={variant}
                            run={runs[variant.id]}
                            modelOptions={modelOptions}
                            canRemove={variants.length > 1}
                            onChange={(patch) => updateVariant(variant.id, patch)}
                            onRemove={() => removeVariant(variant.id)}
                            onRun={() => void runVariant(variant, metadata)}
                            onStop={() => stop(variant.id)}
                            onAddToDataset={() => {
                                const run = runs[variant.id]
                                if (!run?.text) return
                                const runMessages = usePlaygroundStore
                                    .getState()
                                    .messages.filter((m) => m.text.trim())
                                setDatasetPayload({
                                    input: {
                                        messages: runMessages.map((m) => ({
                                            role: m.role,
                                            content: m.text,
                                        })),
                                    },
                                    expectedOutput: { output: run.text },
                                    metadata: {
                                        source: 'playground',
                                        model: variant.model,
                                    },
                                    sourceTraceId: run.traceId,
                                })
                            }}
                        />
                    ))}
                    {variants.length < MAX_VARIANTS && (
                        <button
                            type="button"
                            onClick={addVariant}
                            className="shrink-0 w-10 rounded-lg border border-dashed border-brand-main-500 text-white/30 light:text-black/30 hover:text-white/70 light:hover:text-black/70 hover:border-brand-secondary-500/50 transition-colors flex items-center justify-center"
                            title="Add a model variant to compare side by side"
                        >
                            <Plus className="h-4 w-4" />
                        </button>
                    )}
                </div>
            </div>

            {/* Cross-variant compare strip */}
            {variantTraceIds.length >= 2 && (
                <div className="shrink-0 rounded border border-brand-main-600 bg-brand-main-800/40 px-3 py-2 text-xs text-white/60 light:text-black/60 flex items-center gap-3">
                    <GitCompare className="h-3.5 w-3.5 text-brand-secondary-300" />
                    <span>Both runs are traced. Inspect them side by side:</span>
                    <Link
                        to="/observability/traces/compare"
                        search={{ a: variantTraceIds[0], b: variantTraceIds[1] }}
                        className="text-brand-secondary-300 hover:text-brand-secondary-200"
                    >
                        Compare {variantTraceIds.length > 2 ? 'A and B' : 'traces'}
                    </Link>
                </div>
            )}

            <AddToDatasetDialog
                open={datasetPayload !== null}
                onOpenChange={(open) => !open && setDatasetPayload(null)}
                payload={datasetPayload}
                sourceLabel="playground run"
            />
        </div>
    )
}
