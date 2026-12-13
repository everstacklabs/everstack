import { ListEmpty } from '@/components/layout/shell/list-empty'
import { createFileRoute, Link } from '@tanstack/react-router'
import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { Button, Input } from '@everstack/ui/components'
import {
    BookOpen,
    Braces,
    Database,
    Eraser,
    GitCompare,
    Globe,
    MessageSquare,
    Play,
    Save,
    SlidersHorizontal,
    Sparkles,
    Square,
    Triangle,
    Workflow,
    X,
} from 'lucide-react'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews, type PageView } from '@/components/layout/shell/page-views'
import {
    DetailHeading,
    OverflowMenu,
    PrimaryAction,
    QUIET_BUTTON,
} from '@/components/layout/shell/toolbar-controls'
import { cn } from '@everstack/utils/functions/cn'
import { replayMask } from '@/lib/replay-privacy'
import { listGatewayModels } from '@/server/gateway'
import {
    MAX_VARIANTS,
    serializePlaygroundConfig,
    usePlaygroundStore,
    type OutputFormat,
    type PlaygroundVariant,
    type TaskType,
    type TemplatingEngine,
} from '@/stores/playground-store'
import { usePlayground, useUpdatePlayground } from '@/hooks/evaluations/use-playgrounds'
import {
    isQuickRunRunnable,
    useAnyRunning,
    usePlaygroundCanRun,
    usePlaygroundMetadata,
    usePlaygroundRunStore,
    taskReadinessError,
    type VariantRunState,
} from '@/stores/playground-run-store'
import { AddTaskMenu } from '@/components/playground/add-task-menu'
import { MessageComposer } from '@/components/playground/message-composer'
import { PromptDiff } from '@/components/playground/prompt-diff'
import { RunGrid } from '@/components/playground/run-grid'
import { ScorerPicker } from '@/components/playground/scorer-picker'
import { TaskTestPanel } from '@/components/playground/task-test-panel'
import { TaskTypeEditor } from '@/components/playground/task-type-editor'
import { ExperimentsButton } from '@/components/playground/experiments-button'
import { parseMessagesAttribute } from '@/components/playground/prefill'
import { LoadPromptDialog, SavePromptDialog } from '@/components/playground/prompt-dialogs'
import {
    AddToDatasetDialog,
    type AddToDatasetPayload,
} from '@/components/evaluations/add-to-dataset-dialog'

const { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui

/** An inline link: quiet text with a hairline underline, as on the other console pages. */
const LINK =
    'inline-flex items-center gap-1.5 text-brand-main-200 underline decoration-[var(--es-edge-strong)] underline-offset-4 transition-colors hover:text-brand-main-50'

type WorkbenchMode = 'try' | 'dataset' | 'compare'
type PlaygroundPane = 'tasks' | 'editor' | 'settings' | 'results'

const PANES: PageView<PlaygroundPane>[] = [
    { key: 'tasks', label: 'Tasks' },
    { key: 'editor', label: 'Editor' },
    { key: 'settings', label: 'Settings' },
    { key: 'results', label: 'Results' },
]

const playgroundSearchSchema = z.object({
    /** Bind the editor to a saved playground document. */
    id: z.string().optional(),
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

const TASK_META: Record<TaskType, { label: string; icon: typeof MessageSquare }> = {
    prompt: { label: 'Prompt', icon: MessageSquare },
    workflow: { label: 'Workflow', icon: Workflow },
    remote: { label: 'Remote eval', icon: Globe },
    scorer: { label: 'Scorer', icon: Triangle },
}

/** A pane's header: one 44px line, so the three panes' rules line up. */
const PANE_HEADER = 'flex min-h-11 shrink-0 items-center gap-2 border-b border-[var(--es-edge)] px-4 py-1.5'
const PANE_TITLE = 'flex items-center gap-2 text-[13px] font-medium text-brand-main-50'

function EvaluationsPlaygroundPage() {
    const search = Route.useSearch()

    const variants = usePlaygroundStore((s) => s.variants)
    const rows = usePlaygroundStore((s) => s.rows)
    const scorerConfigIds = usePlaygroundStore((s) => s.scorerConfigIds)
    const removeVariant = usePlaygroundStore((s) => s.removeVariant)
    const updateVariant = usePlaygroundStore((s) => s.updateVariant)
    const loadConversation = usePlaygroundStore((s) => s.loadConversation)
    const diffMode = usePlaygroundStore((s) => s.diffMode)
    const setDiffMode = usePlaygroundStore((s) => s.setDiffMode)
    const playgroundId = usePlaygroundStore((s) => s.playgroundId)
    const playgroundName = usePlaygroundStore((s) => s.playgroundName)
    const hydrateFromConfig = usePlaygroundStore((s) => s.hydrateFromConfig)
    const setPlaygroundName = usePlaygroundStore((s) => s.setPlaygroundName)

    // Bind to a saved doc when ?id= is present: fetch it and hydrate once per id.
    const { data: doc } = usePlayground(search.id ?? '')
    const updatePlaygroundMutation = useUpdatePlayground()
    const loadedDocRef = useRef<string | null>(null)
    useEffect(() => {
        if (!search.id || !doc || doc.id !== search.id) return
        if (loadedDocRef.current === doc.id) return
        loadedDocRef.current = doc.id
        hydrateFromConfig({
            id: doc.id,
            name: doc.name,
            config: (doc.config ?? {}) as Record<string, unknown>,
        })
    }, [search.id, doc, hydrateFromConfig])

    // Autosave: debounce store changes back to the bound doc.
    useEffect(() => {
        if (!playgroundId) return
        let timer: ReturnType<typeof setTimeout> | undefined
        const schedule = () => {
            clearTimeout(timer)
            timer = setTimeout(() => {
                updatePlaygroundMutation.mutate({
                    id: playgroundId,
                    name: playgroundName,
                    config: serializePlaygroundConfig() as Record<string, unknown>,
                })
            }, 900)
        }
        const unsub = usePlaygroundStore.subscribe(schedule)
        return () => {
            clearTimeout(timer)
            unsub()
        }
        // Re-subscribe when the bound doc changes; mutation ref is stable enough.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [playgroundId, playgroundName])

    const runs = usePlaygroundRunStore((s) => s.runs)
    const runVariant = usePlaygroundRunStore((s) => s.runVariant)
    const runAll = usePlaygroundRunStore((s) => s.runAll)
    const stop = usePlaygroundRunStore((s) => s.stop)
    const stopAll = usePlaygroundRunStore((s) => s.stopAll)
    const clearRuns = usePlaygroundRunStore((s) => s.clear)

    const metadata = usePlaygroundMetadata()
    const canRun = usePlaygroundCanRun()
    const anyRunning = useAnyRunning()

    const [mode, setMode] = useState<WorkbenchMode>('try')
    const [pane, setPane] = useState<PlaygroundPane>('editor')
    const [selectedVariantId, setSelectedVariantId] = useState<string | null>(null)
    const [datasetPayload, setDatasetPayload] = useState<AddToDatasetPayload | null>(null)
    const [savePromptVariant, setSavePromptVariant] = useState<PlaygroundVariant | null>(null)
    const [loadPromptOpen, setLoadPromptOpen] = useState(false)

    useEffect(() => {
        if (!variants.length) return
        if (!selectedVariantId || !variants.some((variant) => variant.id === selectedVariantId)) {
            setSelectedVariantId(variants[0].id)
        }
    }, [selectedVariantId, variants])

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
                ...prefill.filter((message) => message.role !== 'system' || !search.system),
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
    const modelOptions = (providerModels ?? []).flatMap((provider) =>
        provider.models.map((model) => `@${provider.provider}/${model}`),
    )

    // Cmd/Ctrl+Enter runs every variant. Controls live in the topbar, but the
    // shortcut stays bound to the page where the composer has focus.
    const canRunRef = useRef(canRun)
    canRunRef.current = canRun
    useEffect(() => {
        const onKeyDown = (event: KeyboardEvent) => {
            if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
                event.preventDefault()
                if (canRunRef.current) void runAll(metadata)
            }
        }
        window.addEventListener('keydown', onKeyDown)
        return () => window.removeEventListener('keydown', onKeyDown)
    }, [runAll, metadata])

    const activeVariant = variants.find((variant) => variant.id === selectedVariantId) ?? variants[0]
    const activeIndex = Math.max(
        0,
        variants.findIndex((variant) => variant.id === activeVariant?.id),
    )
    const activeRun = activeVariant ? runs[activeVariant.id] : undefined
    const activeQuickCanRun = activeVariant ? isQuickRunRunnable(activeVariant) : false

    const variantTraceIds = variants
        .map((variant) => runs[variant.id]?.traceId)
        .filter((id): id is string => Boolean(id))

    const addActiveOutputToDataset = () => {
        if (!activeVariant) return
        const run = runs[activeVariant.id]
        if (!run?.text) return
        const runMessages = activeVariant.messages.filter((message) => message.text.trim())
        setDatasetPayload({
            input: {
                messages: runMessages.map((message) => ({
                    role: message.role,
                    content: message.text,
                })),
            },
            expectedOutput: { output: run.text },
            metadata: {
                source: 'playground',
                model: activeVariant.model,
            },
            sourceTraceId: run.traceId,
        })
    }

    return (
        <div className="@container/playground flex h-full min-w-0 w-full flex-col overflow-hidden">
            <PlaygroundToolbar
                mode={mode}
                setMode={(next) => {
                    setMode(next)
                    setPane(next === 'try' ? 'editor' : 'results')
                }}
                playgroundId={playgroundId}
                playgroundName={playgroundName}
                setPlaygroundName={setPlaygroundName}
                saving={updatePlaygroundMutation.isPending}
                variants={variants}
                rowsCount={rows.length}
                activeVariant={activeVariant}
                activeRun={activeRun}
                canRun={canRun}
                activeCanRun={activeQuickCanRun}
                anyRunning={anyRunning}
                onLoadPrompt={() => setLoadPromptOpen(true)}
                onSavePrompt={() => activeVariant && setSavePromptVariant(activeVariant)}
                onRunActive={() => {
                    setPane('results')
                    if (activeVariant) void runVariant(activeVariant, metadata)
                }}
                onRunAll={() => {
                    setPane('results')
                    void runAll(metadata)
                }}
                onStopActive={() => activeVariant && stop(activeVariant.id)}
                onStopAll={stopAll}
                onClear={clearRuns}
            />

            {search.fromTrace && (
                <TraceBanner
                    fromTrace={search.fromTrace}
                    compareTraceId={variantTraceIds[0]}
                />
            )}

            {/* Keep the editor mounted when the rails collapse so drafts and
                scroll positions survive switching panels on narrow screens. */}
            <div className="shrink-0 border-b border-[var(--es-edge)] px-2 py-1.5 @min-[54rem]/playground:hidden">
                <PageViews label="Playground panels" value={pane} onChange={setPane} tabs={PANES} />
            </div>
            <div className="grid min-h-0 flex-1 grid-cols-1 grid-rows-1 overflow-hidden @min-[54rem]/playground:grid-cols-[minmax(0,1fr)_280px] @min-[54rem]/playground:grid-rows-[minmax(0,52%)_minmax(0,1fr)] @min-[70rem]/playground:grid-cols-[minmax(0,1fr)_330px]">
                <div className={cn(
                    'grid min-h-0 min-w-0 grid-cols-1 grid-rows-1 @min-[54rem]/playground:grid-cols-[160px_minmax(0,1fr)] @min-[54rem]/playground:border-b @min-[70rem]/playground:grid-cols-[230px_minmax(0,1fr)] border-[var(--es-edge)]',
                    pane !== 'tasks' && '@max-[54rem]/playground:[&>aside]:hidden',
                    pane !== 'editor' && '@max-[54rem]/playground:[&>section]:hidden',
                    (pane === 'results' || pane === 'settings') && '@max-[54rem]/playground:hidden',
                )}>
                    <TaskRail
                        variants={variants}
                        selectedVariantId={activeVariant?.id}
                        onSelect={(id) => {
                            setSelectedVariantId(id)
                            setPane('editor')
                        }}
                        onRemove={(id) => {
                            removeVariant(id)
                            if (selectedVariantId === id) {
                                const next = variants.find((variant) => variant.id !== id)
                                setSelectedVariantId(next?.id ?? null)
                            }
                        }}
                    />
                    {activeVariant && (
                        <PromptStudio
                            activeVariant={activeVariant}
                            activeIndex={activeIndex}
                            baseVariant={variants[0]}
                            diffMode={diffMode}
                            setDiffMode={setDiffMode}
                        />
                    )}
                </div>
                <div className={cn(
                    'grid min-h-0 min-w-0 @min-[54rem]/playground:col-start-2 @min-[54rem]/playground:row-span-2 @min-[54rem]/playground:row-start-1 @min-[54rem]/playground:border-l border-[var(--es-edge)]',
                    pane !== 'settings' && '@max-[54rem]/playground:hidden',
                )}>
                    {activeVariant && (
                        <SettingsRail
                            variant={activeVariant}
                            modelOptions={modelOptions}
                            rowsCount={rows.length}
                            scorerCount={scorerConfigIds.length}
                            onChange={(patch) => updateVariant(activeVariant.id, patch)}
                        />
                    )}
                </div>

                <div className={cn(
                    'min-h-0 min-w-0 @min-[54rem]/playground:col-start-1 @min-[54rem]/playground:row-start-2',
                    pane !== 'results' && '@max-[54rem]/playground:hidden',
                )}>
                    {mode === 'try' && activeVariant ? (
                        <TryConsole
                            variant={activeVariant}
                            run={activeRun}
                            onAddToDataset={addActiveOutputToDataset}
                        />
                    ) : (
                        <RunGrid focus={mode === 'compare' ? 'compare' : 'dataset'} />
                    )}
                </div>
            </div>

            {variantTraceIds.length >= 2 && mode === 'compare' && (
                <div className="shrink-0 border-t border-[var(--es-edge)] px-4 py-2 text-xs">
                    <Link
                        to="/observability/traces/compare"
                        search={{ a: variantTraceIds[0], b: variantTraceIds[1] }}
                        className={LINK}
                    >
                        <GitCompare className="h-3.5 w-3.5" />
                        Compare traces from the first two completed tasks
                    </Link>
                </div>
            )}

            <AddToDatasetDialog
                open={datasetPayload !== null}
                onOpenChange={(open) => !open && setDatasetPayload(null)}
                payload={datasetPayload}
                sourceLabel="playground run"
            />

            <LoadPromptDialog open={loadPromptOpen} onOpenChange={setLoadPromptOpen} />

            <SavePromptDialog
                open={savePromptVariant !== null}
                onOpenChange={(open) => !open && setSavePromptVariant(null)}
                configVariant={savePromptVariant ?? undefined}
            />
        </div>
    )
}

/**
 * The page's one toolbar row: back to Playgrounds with the playground's name
 * and save state, the workbench views, the rare prompt actions in the overflow
 * menu, Experiments, the selected task's run control and Run all as the
 * primary action. Cmd/Ctrl+Enter runs all from anywhere on the page.
 */
function PlaygroundToolbar({
    mode,
    setMode,
    playgroundId,
    playgroundName,
    setPlaygroundName,
    saving,
    variants,
    rowsCount,
    activeVariant,
    activeRun,
    canRun,
    activeCanRun,
    anyRunning,
    onLoadPrompt,
    onSavePrompt,
    onRunActive,
    onRunAll,
    onStopActive,
    onStopAll,
    onClear,
}: {
    mode: WorkbenchMode
    setMode: (mode: WorkbenchMode) => void
    playgroundId?: string
    playgroundName?: string
    setPlaygroundName: (name: string) => void
    saving: boolean
    variants: PlaygroundVariant[]
    rowsCount: number
    activeVariant?: PlaygroundVariant
    activeRun?: VariantRunState
    canRun: boolean
    activeCanRun: boolean
    anyRunning: boolean
    onLoadPrompt: () => void
    onSavePrompt: () => void
    onRunActive: () => void
    onRunAll: () => void
    onStopActive: () => void
    onStopAll: () => void
    onClear: () => void
}) {
    const activeRunning = activeRun?.status === 'running'
    const views: PageView<WorkbenchMode>[] = [
        { key: 'try', label: 'Try' },
        { key: 'dataset', label: 'Dataset', count: rowsCount },
        { key: 'compare', label: 'Compare', count: variants.length },
    ]

    return (
        <>
            <PageToolbar>
                <DetailHeading
                    backTo="/evaluations/playgrounds"
                    backLabel="Playgrounds"
                    title={
                        playgroundId ? (
                            <input
                                value={playgroundName ?? ''}
                                onChange={(event) => setPlaygroundName(event.target.value)}
                                placeholder="Untitled playground"
                                aria-label="Playground name"
                                className="min-w-0 max-w-[min(16rem,40vw)] rounded-sm bg-transparent font-medium text-brand-main-50 outline-none [field-sizing:content] placeholder:text-brand-main-450 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                            />
                        ) : (
                            'Playground'
                        )
                    }
                    meta={saving ? 'Saving' : playgroundId ? 'Saved' : 'Scratch'}
                />
                <PageViews<WorkbenchMode> label="Workbench" value={mode} onChange={setMode} tabs={views} />
            </PageToolbar>
            <PageTabsTrailing>
                <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5">
                    <OverflowMenu
                        label="Prompt actions"
                        actions={[
                            { key: 'load', label: 'Load prompt', icon: <BookOpen />, onSelect: onLoadPrompt },
                            {
                                key: 'save',
                                label: 'Save prompt',
                                icon: <Save />,
                                onSelect: onSavePrompt,
                                disabled: !activeVariant,
                            },
                            'separator',
                            { key: 'clear', label: 'Clear results', icon: <Eraser />, onSelect: onClear },
                        ]}
                    />
                    <ExperimentsButton />
                    {activeRunning ? (
                        <Button variant="outline" className="h-7" onClick={onStopActive}>
                            <Square aria-hidden />
                            Stop task
                        </Button>
                    ) : (
                        // A disabled Button takes no pointer events, so its wrapper carries the reason.
                        <span
                            className="inline-flex"
                            title={
                                activeVariant ? (taskReadinessError(activeVariant, 'quick') ?? undefined) : undefined
                            }
                        >
                            <Button variant="transparent" className={QUIET_BUTTON} onClick={onRunActive} disabled={!activeCanRun}>
                                <Play aria-hidden />
                                Run task
                            </Button>
                        </span>
                    )}
                    {anyRunning ? (
                        <PrimaryAction compact
                            label="Stop all"
                            variant="destructive"
                            icon={<Square aria-hidden />}
                            className="h-7"
                            onClick={onStopAll}
                        >
                            <Square aria-hidden />
                            Stop all
                        </PrimaryAction>
                    ) : (
                        <PrimaryAction compact
                            label="Run all"
                            icon={<Play aria-hidden />}
                            className="h-7"
                            onClick={onRunAll}
                            disabled={!canRun}
                        >
                            <Play aria-hidden />
                            Run all
                        </PrimaryAction>
                    )}
                </div>
            </PageTabsTrailing>

        </>
    )
}

function TraceBanner({
    fromTrace,
    compareTraceId,
}: {
    fromTrace: string
    compareTraceId?: string
}) {
    return (
        <div className="flex shrink-0 items-center justify-between gap-3 border-b border-[var(--es-edge)] px-4 py-2 text-xs text-brand-main-300">
            <span {...replayMask}>Re-running from trace {fromTrace.slice(0, 12)}...</span>
            <Link
                to="/observability/traces/compare"
                search={{
                    a: fromTrace,
                    ...(compareTraceId ? { b: compareTraceId } : {}),
                }}
                className={LINK}
            >
                <GitCompare className="h-3.5 w-3.5" />
                Compare with original
            </Link>
        </div>
    )
}

function TaskRail({
    variants,
    selectedVariantId,
    onSelect,
    onRemove,
}: {
    variants: PlaygroundVariant[]
    selectedVariantId?: string
    onSelect: (id: string) => void
    onRemove: (id: string) => void
}) {
    return (
        <aside className="flex min-h-0 flex-col @min-[54rem]/playground:border-r border-[var(--es-edge)]">
            <div className={PANE_HEADER}>
                <h2 className={PANE_TITLE}>Tasks</h2>
                <span className="font-mono text-[11px] tabular-nums text-brand-main-450">
                    {variants.length}/{MAX_VARIANTS}
                </span>
            </div>
            <div className="min-h-0 flex-1 space-y-0.5 overflow-auto p-2">
                {variants.map((variant, index) => {
                    const meta = TASK_META[variant.type]
                    const Icon = meta.icon
                    const active = variant.id === selectedVariantId
                    return (
                        <button
                            key={variant.id}
                            type="button"
                            onClick={() => onSelect(variant.id)}
                            aria-current={active || undefined}
                            className={cn(
                                'group flex w-full items-start gap-2 rounded-md px-2.5 py-2 text-left outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                                active
                                    ? 'bg-[var(--es-press)] shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
                                    : 'hover:bg-[var(--es-hover)]',
                            )}
                        >
                            <span
                                className={cn(
                                    'mt-px font-mono text-xs',
                                    active ? 'text-brand-main-50' : 'text-brand-main-400',
                                )}
                            >
                                {taskLabel(index)}
                            </span>
                            <Icon className="mt-0.5 size-3.5 shrink-0 text-brand-main-400" aria-hidden />
                            <span className="min-w-0 flex-1">
                                <span
                                    className={cn(
                                        'block truncate text-[13px]',
                                        active ? 'text-brand-main-50' : 'text-brand-main-200',
                                    )}
                                    {...replayMask}
                                >
                                    {taskTitle(variant)}
                                </span>
                                <span className="mt-0.5 block truncate text-xs text-brand-main-400">
                                    {variant.type === 'prompt'
                                        ? `${variant.messages.filter((message) => message.text.trim()).length} messages`
                                        : variant.type === 'workflow'
                                          ? variant.workflow?.id
                                              ? 'Backend workflow'
                                              : 'Pick a workflow'
                                        : meta.label}
                                </span>
                            </span>
                            {variants.length > 1 && (
                                <span
                                    role="button"
                                    tabIndex={0}
                                    onClick={(event) => {
                                        event.stopPropagation()
                                        onRemove(variant.id)
                                    }}
                                    onKeyDown={(event) => {
                                        if (event.key === 'Enter' || event.key === ' ') {
                                            event.preventDefault()
                                            event.stopPropagation()
                                            onRemove(variant.id)
                                        }
                                    }}
                                    className="-mr-1 grid size-5 shrink-0 place-items-center rounded text-brand-main-400 opacity-0 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 [@media(hover:none)]:opacity-100 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] group-hover:opacity-100"
                                    aria-label="Remove task"
                                >
                                    <X className="size-3.5" />
                                </span>
                            )}
                        </button>
                    )
                })}
            </div>
            {variants.length < MAX_VARIANTS && (
                <div className="border-t border-[var(--es-edge)] p-2">
                    <AddTaskMenu />
                </div>
            )}
        </aside>
    )
}

function PromptStudio({
    activeVariant,
    activeIndex,
    baseVariant,
    diffMode,
    setDiffMode,
}: {
    activeVariant: PlaygroundVariant
    activeIndex: number
    baseVariant?: PlaygroundVariant
    diffMode: boolean
    setDiffMode: (on: boolean) => void
}) {
    const meta = TASK_META[activeVariant.type]
    const Icon = meta.icon
    const variables = useMemo(() => extractVariables(activeVariant), [activeVariant])
    const canDiff = Boolean(baseVariant && activeVariant.id !== baseVariant.id)

    return (
        <section className="flex min-h-0 min-w-0 flex-col">
            <div className={cn(PANE_HEADER, 'justify-between gap-3')}>
                <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1">
                    <div className="flex items-center gap-2">
                        <span className="font-mono text-xs text-brand-main-400">{taskLabel(activeIndex)}</span>
                        <Icon className="size-3.5 text-brand-main-400" aria-hidden />
                        <h2 className="truncate text-[13px] font-medium text-brand-main-50">{meta.label}</h2>
                    </div>
                    <VariableStrip variables={variables} />
                </div>
                {canDiff && (
                    <button
                        type="button"
                        onClick={() => setDiffMode(!diffMode)}
                        aria-pressed={diffMode}
                        className={cn(
                            QUIET_BUTTON,
                            'shrink-0',
                            diffMode && 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]',
                        )}
                    >
                        <GitCompare aria-hidden />
                        Diff from A
                    </button>
                )}
            </div>

            <div className="min-h-0 flex-1 overflow-auto px-4 py-2">
                {activeVariant.type !== 'prompt' ? (
                    <TaskTypeEditor variant={activeVariant} />
                ) : diffMode && canDiff && baseVariant ? (
                    <div className="h-full min-h-[260px]">
                        <PromptDiff base={baseVariant} variant={activeVariant} />
                    </div>
                ) : (
                    <MessageComposer variantId={activeVariant.id} />
                )}
            </div>
        </section>
    )
}

function VariableStrip({ variables }: { variables: string[] }) {
    return (
        <div className="flex min-h-5 flex-wrap items-center gap-2 text-xs">
            <span className="inline-flex items-center gap-1 text-brand-main-400">
                <Braces className="size-3" aria-hidden />
                Variables
            </span>
            {variables.length === 0 ? (
                <span className="text-brand-main-450">None detected</span>
            ) : (
                variables.map((variable) => (
                    <span
                        key={variable}
                        {...replayMask}
                        className={cn(
                            'font-mono',
                            variable === 'input' || variable === 'expected' ? 'text-brand-main-200' : 'text-warning',
                        )}
                    >
                        {'{{'}
                        {variable}
                        {'}}'}
                    </span>
                ))
            )}
        </div>
    )
}

function SettingsRail({
    variant,
    modelOptions,
    rowsCount,
    scorerCount,
    onChange,
}: {
    variant: PlaygroundVariant
    modelOptions: string[]
    rowsCount: number
    scorerCount: number
    onChange: (patch: Partial<Omit<PlaygroundVariant, 'id' | 'messages'>>) => void
}) {
    const variables = useMemo(() => extractVariables(variant), [variant])
    const unsupportedVariables = variables.filter(
        (variable) => variable !== 'input' && variable !== 'expected',
    )

    return (
        <aside className="flex min-h-0 min-w-0 flex-col overflow-hidden">
            <div className={PANE_HEADER}>
                <h2 className={PANE_TITLE}>
                    <SlidersHorizontal className="size-3.5 text-brand-main-400" aria-hidden />
                    Run settings
                </h2>
            </div>

            <div className="min-h-0 flex-1 space-y-5 overflow-y-auto px-4 py-4 [scrollbar-color:var(--es-scroll-thumb)_transparent] [scrollbar-gutter:stable]">
                {variant.type === 'prompt' ? (
                    <>
                <section className="space-y-2">
                    <SectionLabel>Model</SectionLabel>
                    {modelOptions.length > 0 ? (
                        <Select
                            value={variant.model}
                            onValueChange={(model) => onChange({ model })}
                        >
                            <SelectTrigger className="h-8 text-xs">
                                <SelectValue placeholder="Pick a model" />
                            </SelectTrigger>
                            <SelectContent>
                                {modelOptions.map((model) => (
                                    <SelectItem
                                        key={model}
                                        value={model}
                                        className="text-xs"
                                    >
                                        {model}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    ) : (
                        <Input
                            type="text"
                            value={variant.model}
                            onChange={(event) => onChange({ model: event.target.value })}
                            placeholder="@openai/gpt-4o-mini"
                            aria-label="Model"
                            className="h-8 font-mono text-xs text-brand-main-50 md:text-xs"
                        />
                    )}
                </section>

                <section className="space-y-4">
                    <SectionLabel>Sampling</SectionLabel>
                    <SliderField
                        label="Temperature"
                        value={variant.temperature}
                        min={0}
                        max={2}
                        step={0.05}
                        display={variant.temperature.toFixed(2)}
                        onChange={(value) => onChange({ temperature: value })}
                    />
                    <SliderField
                        label="Top P"
                        value={variant.topP ?? 1}
                        min={0}
                        max={1}
                        step={0.01}
                        display={variant.topP !== undefined ? variant.topP.toFixed(2) : 'default'}
                        onChange={(value) => onChange({ topP: value })}
                    />
                    <label className="block">
                        <span className="flex items-center justify-between text-xs text-brand-main-300">
                            Max tokens
                            <span className="font-mono tabular-nums text-brand-main-400">
                                {variant.maxTokens ?? 'default'}
                            </span>
                        </span>
                        <Input
                            type="number"
                            min={1}
                            value={variant.maxTokens ?? ''}
                            placeholder="default"
                            onChange={(event) =>
                                onChange({
                                    maxTokens: event.target.value
                                        ? Math.max(1, Number(event.target.value))
                                        : undefined,
                                })
                            }
                            className="mt-1.5 h-8 font-mono text-xs text-brand-main-50 md:text-xs"
                        />
                    </label>
                </section>

                <section className="grid grid-cols-2 gap-3">
                    <div className="space-y-2">
                        <SectionLabel>Output</SectionLabel>
                        <Select
                            value={variant.outputFormat ?? 'text'}
                            onValueChange={(format) => onChange({ outputFormat: format as OutputFormat })}
                        >
                            <SelectTrigger className="h-8 text-xs">
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="text" className="text-xs">
                                    Text
                                </SelectItem>
                                <SelectItem
                                    value="json_object"
                                    className="text-xs"
                                >
                                    JSON
                                </SelectItem>
                            </SelectContent>
                        </Select>
                    </div>
                    <div className="space-y-2">
                        <SectionLabel>Template</SectionLabel>
                        <Select
                            value={variant.templating}
                            onValueChange={(templating) =>
                                onChange({ templating: templating as TemplatingEngine })
                            }
                        >
                            <SelectTrigger className="h-8 text-xs">
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                {(['mustache', 'jinja', 'none'] as TemplatingEngine[]).map((templating) => (
                                    <SelectItem
                                        key={templating}
                                        value={templating}
                                        className="text-xs"
                                    >
                                        {templating === 'none' ? 'None' : templating}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    </div>
                </section>
                    </>
                ) : (
                    <section className="space-y-2">
                        <SectionLabel>Backend task</SectionLabel>
                        <div className="rounded-lg bg-[var(--es-control-bg)] px-3 py-2 text-xs leading-relaxed text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge)]">
                            {taskReadinessError(variant) ?? 'Ready to run from the sample input or dataset grid.'}
                        </div>
                    </section>
                )}

                <section className="space-y-2">
                    <SectionLabel>Evaluation</SectionLabel>
                    <div className="grid grid-cols-2 gap-3 text-xs">
                        <div className="border-l border-[var(--es-edge-strong)] pl-3">
                            <div className="text-brand-main-400">Rows</div>
                            <div className="mt-1 text-[13px] tabular-nums text-brand-main-50">{rowsCount}</div>
                        </div>
                        <div className="border-l border-[var(--es-edge-strong)] pl-3">
                            <div className="text-brand-main-400">Scorers</div>
                            <div className="mt-1 text-[13px] tabular-nums text-brand-main-50">{scorerCount}</div>
                        </div>
                    </div>
                    <ScorerPicker />
                </section>

                <section className="space-y-2">
                    <SectionLabel>Variable health</SectionLabel>
                    {unsupportedVariables.length === 0 ? (
                        <p className="text-xs leading-relaxed text-brand-main-400">
                            Dataset variables are ready for input and expected fields.
                        </p>
                    ) : (
                        <p className="text-xs leading-relaxed text-warning">
                            Unsupported fields: {unsupportedVariables.join(', ')}
                        </p>
                    )}
                </section>
            </div>
        </aside>
    )
}

function SectionLabel({ children }: { children: React.ReactNode }) {
    return (
        <h3 className="text-xs font-medium text-brand-main-300">{children}</h3>
    )
}

function SliderField({
    label,
    value,
    min,
    max,
    step,
    display,
    onChange,
}: {
    label: string
    value: number
    min: number
    max: number
    step: number
    display: string
    onChange: (value: number) => void
}) {
}

function TryConsole({
    variant,
    run,
    onAddToDataset,
}: {
    variant: PlaygroundVariant
    run?: VariantRunState
    onAddToDataset: () => void
}) {
    const streaming = run?.status === 'running'

    return (
        <section className="grid h-full min-h-0 grid-cols-1 grid-rows-[minmax(0,1fr)_minmax(0,1fr)] overflow-hidden min-[1280px]:grid-cols-[minmax(0,1fr)_minmax(280px,34%)] min-[1280px]:grid-rows-1">
            <div className="min-h-0 overflow-auto border-b border-[var(--es-edge)] px-4 py-3 min-[1280px]:border-b-0 min-[1280px]:border-r">
                <h2 className={cn(PANE_TITLE, 'mb-3')}>
                    <Sparkles className="size-3.5 text-brand-main-400" aria-hidden />
                    Sample run
                </h2>
                <TaskTestPanel variant={variant} />
            </div>
            <aside className="min-h-0 overflow-auto px-4 py-3">
                <h2 className={cn(PANE_TITLE, 'mb-3')}>
                    <Database className="size-3.5 text-brand-main-400" aria-hidden />
                    Task output
                </h2>
                {run?.status === 'error' ? (
                    <div className="text-[13px] leading-relaxed text-danger" {...replayMask}>
                        {run.error}
                    </div>
                ) : run?.text ? (
                    <div className="space-y-3">
                        <div
                            className="whitespace-pre-wrap text-[13px] leading-relaxed text-brand-main-100"
                            {...replayMask}
                        >
                            {run.text}
                            {streaming && (
                                <span aria-hidden className="ml-0.5 inline-block h-4 w-1.5 bg-brand-main-300 align-text-bottom" />
                            )}
                        </div>
                        <div className="flex flex-wrap items-center gap-3 text-xs tabular-nums text-brand-main-400">
                            {run.ttftMs !== undefined && <span>{run.ttftMs} ms first token</span>}
                            {run.durationMs !== undefined && (
                                <span>{(run.durationMs / 1000).toFixed(2)} s total</span>
                            )}
                            {run.traceId && (
                                <Link
                                    to="/observability/traces"
                                    search={(params: Record<string, unknown>) => ({
                                        ...params,
                                        trace: run.traceId,
                                    })}
                                    className={LINK}
                                >
                                    View trace
                                </Link>
                            )}
                        </div>
                        {!streaming && (
                            <Button variant="outline" className="h-7" onClick={onAddToDataset}>
                                <Database aria-hidden />
                                Add output to dataset
                            </Button>
                        )}
                    </div>
                ) : streaming ? (
                    <div className="text-[13px] text-brand-main-400">Waiting for first token</div>
                ) : (
                    <ListEmpty compact icon={MessageSquare} title="No output yet">
                        Run the selected task to see its response here.
                    </ListEmpty>
                )}
            </aside>
        </section>
    )
}

function extractVariables(variant: PlaygroundVariant): string[] {
    const found = new Set<string>()
    for (const message of variant.messages) {
        for (const match of message.text.matchAll(/\{\{\s*([a-zA-Z0-9_.-]+)\s*\}\}/g)) {
            found.add(match[1])
        }
    }
    return Array.from(found)
}

function taskLabel(index: number) {
    return String.fromCharCode(65 + index)
}

function taskTitle(variant: PlaygroundVariant) {
    if (variant.type === 'prompt') return variant.model || TASK_META.prompt.label
    if (variant.type === 'workflow') return variant.workflow?.name || TASK_META.workflow.label
    if (variant.type === 'remote') return variant.remote?.url || TASK_META.remote.label
    return TASK_META.scorer.label
}
