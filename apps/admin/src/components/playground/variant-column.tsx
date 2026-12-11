import { Link } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import {
    Check,
    Copy,
    Database,
    Play,
    Save,
    SlidersHorizontal,
    Square,
    Timer,
    X,
} from 'lucide-react'
import { useState } from 'react'
import { cn } from '@everstack/utils/functions/cn'
import type { PlaygroundVariant, TemplatingEngine, OutputFormat } from '@/stores/playground-store'
import {
    isQuickRunRunnable,
    taskReadinessError,
    type VariantRunState,
} from '@/stores/playground-run-store'
import { Globe, MessageSquare, Triangle, Workflow as WorkflowIcon } from 'lucide-react'
import type { TaskType } from '@/stores/playground-store'
import { MessageComposer } from './message-composer'
import { PromptDiff } from './prompt-diff'
import { TaskTestPanel } from './task-test-panel'
import { TaskTypeEditor } from './task-type-editor'

const TYPE_META: Record<TaskType, { label: string; icon: typeof MessageSquare; cls: string }> = {
    prompt: { label: 'Prompt', icon: MessageSquare, cls: 'text-brand-main-300 bg-[var(--es-control-bg)]' },
    workflow: { label: 'Workflow', icon: WorkflowIcon, cls: 'text-brand-main-300 bg-[var(--es-control-bg)]' },
    remote: { label: 'Remote eval', icon: Globe, cls: 'text-brand-main-300 bg-[var(--es-control-bg)]' },
    scorer: { label: 'Scorer', icon: Triangle, cls: 'text-brand-main-300 bg-[var(--es-control-bg)]' },
}

function TaskTypeBadge({ type }: { type: TaskType }) {
    const m = TYPE_META[type]
    const Icon = m.icon
    return (
        <span className={`inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] font-medium ${m.cls}`}>
            <Icon className="h-3 w-3" /> {m.label}
        </span>
    )
}

const {
    Card,
    CardContent,
    Popover,
    PopoverContent,
    PopoverTrigger,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
} = ui

const TEMPLATING_LABELS: Record<TemplatingEngine, string> = {
    mustache: 'Mustache',
    jinja: 'Jinja',
    none: 'No templating',
}

type VariantColumnProps = {
    index: number
    variant: PlaygroundVariant
    run?: VariantRunState
    modelOptions: string[]
    canRemove: boolean
    /** When set (diff mode on, this is a comparison task), show a YAML diff vs base. */
    diffBase?: PlaygroundVariant
    onChange: (patch: Partial<Omit<PlaygroundVariant, 'id' | 'messages'>>) => void
    onRemove: () => void
    onRun: () => void
    onStop: () => void
    onAddToDataset?: () => void
    /** Open the Save-prompt dialog for this task's prompt. */
    onSavePrompt?: () => void
}

function ParamsPopover({
    variant,
    onChange,
}: Pick<VariantColumnProps, 'variant' | 'onChange'>) {
    return (
        <Popover>
            <PopoverTrigger asChild>
                <button
                    type="button"
                    className="p-1 rounded text-brand-main-400 hover:text-brand-main-50 hover:bg-[var(--es-control-bg)] transition-colors"
                    title="Sampling parameters"
                >
                    <SlidersHorizontal className="h-3.5 w-3.5" />
                </button>
            </PopoverTrigger>
            <PopoverContent
                align="end"
                className="w-64 p-3 space-y-3"
            >
                <div className="space-y-1">
                    <label className="text-xs text-brand-main-400 flex justify-between">
                        <span>Temperature</span>
                        <span className="font-mono text-brand-main-200">
                            {variant.temperature.toFixed(2)}
                        </span>
                    </label>
                    <input
                        type="range"
                        min={0}
                        max={2}
                        step={0.05}
                        value={variant.temperature}
                        onChange={(e) => onChange({ temperature: Number(e.target.value) })}
                        className="w-full accent-brand-secondary-500"
                    />
                </div>
                <div className="space-y-1">
                    <label className="text-xs text-brand-main-400 flex justify-between">
                        <span>Top P</span>
                        <span className="font-mono text-brand-main-200">
                            {variant.topP !== undefined ? variant.topP.toFixed(2) : 'default'}
                        </span>
                    </label>
                    <input
                        type="range"
                        min={0}
                        max={1}
                        step={0.01}
                        value={variant.topP ?? 1}
                        onChange={(e) => onChange({ topP: Number(e.target.value) })}
                        className="w-full accent-brand-secondary-500"
                    />
                </div>
                <div className="space-y-1">
                    <label className="text-xs text-brand-main-400">
                        Max tokens
                    </label>
                    <input
                        type="number"
                        min={1}
                        value={variant.maxTokens ?? ''}
                        placeholder="default"
                        onChange={(e) =>
                            onChange({
                                maxTokens: e.target.value
                                    ? Math.max(1, Number(e.target.value))
                                    : undefined,
                            })
                        }
                        className="w-full bg-[var(--es-control-bg)] text-xs text-brand-main-100 rounded px-2 py-1.5 border border-[var(--es-edge)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] outline-none font-mono"
                    />
                </div>
            </PopoverContent>
        </Popover>
    )
}

export function VariantColumn({
    index,
    variant,
    run,
    modelOptions,
    canRemove,
    diffBase,
    onChange,
    onRemove,
    onRun,
    onStop,
    onAddToDataset,
    onSavePrompt,
}: VariantColumnProps) {
    const [copied, setCopied] = useState(false)
    const [showTest, setShowTest] = useState(false)
    const status = run?.status ?? 'idle'
    const streaming = status === 'running'
    const quickRunReady = isQuickRunRunnable(variant)
    const quickRunError = taskReadinessError(variant, 'quick')

    const copyOutput = async () => {
        if (!run?.text) return
        try {
            await navigator.clipboard.writeText(run.text)
            setCopied(true)
            setTimeout(() => setCopied(false), 1200)
        } catch {
            toast.error('Could not copy output')
        }
    }

    // Non-prompt tasks get their type-specific config editor. Workflow tasks can
    // be tested with sample input and run across datasets; remote/scorer tasks
    // stay config-only until backend runners exist.
    if (variant.type !== 'prompt') {
        return (
            <Card className="border-[var(--es-edge)] bg-[var(--es-raised-bg)] flex-1 min-w-[300px] overflow-hidden flex flex-col">
                <div className="flex items-center gap-2 px-3 py-2.5 border-b border-[var(--es-edge)]">
                    <span className="text-[11px] font-mono text-brand-main-450 shrink-0">
                        {String.fromCharCode(65 + index)}
                    </span>
                    <TaskTypeBadge type={variant.type} />
                    {variant.type === 'workflow' && (
                        <button
                            type="button"
                            onClick={() => setShowTest((value) => !value)}
                            className={`ml-auto inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] transition-colors ${
                                showTest
                                    ? 'text-brand-main-50 bg-[var(--es-press)]'
                                    : 'text-brand-main-400 hover:text-brand-main-50'
                            }`}
                            title="Test this workflow against a sample input"
                        >
                            <Play className="h-3 w-3" /> Test
                        </button>
                    )}
                    {canRemove && (
                        <button
                            type="button"
                            onClick={onRemove}
                            className={`${variant.type === 'workflow' ? '' : 'ml-auto'} p-1 rounded text-brand-main-450 hover:text-danger transition-colors`}
                            title="Remove task"
                        >
                            <X className="h-3.5 w-3.5" />
                        </button>
                    )}
                </div>
                <div className="p-3.5 flex-1 overflow-auto">
                    <TaskTypeEditor variant={variant} />
                    {variant.type === 'workflow' && showTest && (
                        <div className="mt-4 border-t border-[var(--es-edge)] pt-3">
                            <TaskTestPanel variant={variant} />
                        </div>
                    )}
                </div>
            </Card>
        )
    }

    return (
        <Card className="border-[var(--es-edge)] bg-[var(--es-raised-bg)] flex-1 min-w-[300px] overflow-hidden flex flex-col">
            {/* Header: model picker + params + run controls */}
            <div className="flex items-center gap-1.5 px-2.5 py-2 border-b border-[var(--es-edge)]">
                <span className="text-[11px] font-mono text-brand-main-450 shrink-0">
                    {String.fromCharCode(65 + index)}
                </span>
                <TaskTypeBadge type="prompt" />
                <div className="flex-1 min-w-0">
                    {modelOptions.length > 0 ? (
                        <Select
                            value={variant.model}
                            onValueChange={(model) => onChange({ model })}
                        >
                            <SelectTrigger className="h-7 bg-[var(--es-control-bg)] border-[var(--es-edge)] text-xs">
                                <SelectValue placeholder="Pick a model" />
                            </SelectTrigger>
                            <SelectContent>
                                {modelOptions.map((m) => (
                                    <SelectItem key={m} value={m} className="text-xs text-brand-main-50">
                                        {m}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                    ) : (
                        <input
                            type="text"
                            value={variant.model}
                            onChange={(e) => onChange({ model: e.target.value })}
                            placeholder="@openai/gpt-4o-mini"
                            className="w-full h-7 bg-[var(--es-control-bg)] text-xs text-brand-main-100 rounded px-2 border border-[var(--es-edge)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)] outline-none font-mono"
                        />
                    )}
                </div>
                <ParamsPopover variant={variant} onChange={onChange} />
                {streaming ? (
                    <button
                        type="button"
                        onClick={onStop}
                        className="p-1 rounded text-danger hover:bg-danger-surface transition-colors"
                        title="Stop"
                    >
                        <Square className="h-3.5 w-3.5" />
                    </button>
                ) : (
                    <button
                        type="button"
                        onClick={onRun}
                        disabled={!quickRunReady}
                        className="p-1 rounded text-brand-main-300 hover:bg-[var(--es-hover)] disabled:text-brand-main-450 disabled:hover:bg-transparent transition-colors"
                        title={quickRunError ?? 'Run this variant'}
                    >
                        <Play className="h-3.5 w-3.5" />
                    </button>
                )}
                {canRemove && (
                    <button
                        type="button"
                        onClick={onRemove}
                        className="p-1 rounded text-brand-main-450 hover:text-danger transition-colors"
                        title="Remove variant"
                    >
                        <X className="h-3.5 w-3.5" />
                    </button>
                )}
            </div>

            {/* Messages: this task's prompt, or a read-only YAML diff against base */}
            {diffBase ? (
                <div className="border-b border-[var(--es-edge)] h-[45%] min-h-[160px] overflow-hidden">
                    <PromptDiff base={diffBase} variant={variant} />
                    <div className="px-2.5 py-1 text-[11px] text-brand-main-450">
                        Diff vs base task. Turn off Diff to edit.
                    </div>
                </div>
            ) : (
                <div className="border-b border-[var(--es-edge)] max-h-[45%] overflow-auto p-2.5">
                    <div className="flex items-center justify-between mb-1.5 gap-2">
                        <span className="text-xs text-brand-main-400">
                            Messages
                        </span>
                        <div className="flex items-center gap-1.5">
                            <button
                                type="button"
                                onClick={() => setShowTest((v) => !v)}
                                className={`inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] transition-colors ${
                                    showTest
                                        ? 'text-brand-main-50 bg-[var(--es-press)]'
                                        : 'text-brand-main-400 hover:text-brand-main-50'
                                }`}
                                title="Test this prompt against a sample input"
                            >
                                <Play className="h-3 w-3" /> Test
                            </button>
                            {onSavePrompt && (
                                <button
                                    type="button"
                                    onClick={onSavePrompt}
                                    className="inline-flex items-center gap-1 rounded px-1.5 py-0.5 text-[11px] text-brand-main-400 hover:text-brand-main-50 transition-colors"
                                    title="Save this task's prompt to the library"
                                >
                                    <Save className="h-3 w-3" /> Save prompt
                                </button>
                            )}
                        <Select
                            value={variant.outputFormat ?? 'text'}
                            onValueChange={(f) => onChange({ outputFormat: f as OutputFormat })}
                        >
                            <SelectTrigger className="h-6 w-auto gap-1 bg-transparent border-[var(--es-edge)] text-[11px] px-1.5 py-0 text-brand-main-300">
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="text" className="text-xs text-brand-main-50">
                                    Text output
                                </SelectItem>
                                <SelectItem value="json_object" className="text-xs text-brand-main-50">
                                    JSON output
                                </SelectItem>
                            </SelectContent>
                        </Select>
                        <Select
                            value={variant.templating}
                            onValueChange={(t) => onChange({ templating: t as TemplatingEngine })}
                        >
                            <SelectTrigger className="h-6 w-auto gap-1 bg-transparent border-[var(--es-edge)] text-[11px] px-1.5 py-0 text-brand-main-300">
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                {(['mustache', 'jinja', 'none'] as TemplatingEngine[]).map((t) => (
                                    <SelectItem key={t} value={t} className="text-xs text-brand-main-50">
                                        {TEMPLATING_LABELS[t]}
                                    </SelectItem>
                                ))}
                            </SelectContent>
                        </Select>
                        </div>
                    </div>
                    <MessageComposer variantId={variant.id} />
                    {showTest && <TaskTestPanel variant={variant} />}
                </div>
            )}

            {/* Output (quick single-run preview; grid runs live below) */}
            <CardContent className="flex-1 overflow-auto font-mono text-xs !p-3">
                {status === 'error' ? (
                    <pre className="whitespace-pre-wrap text-danger">{run?.error}</pre>
                ) : run?.text ? (
                    <pre className="whitespace-pre-wrap text-brand-main-100 leading-relaxed">
                        {run.text}
                        {streaming && (
                            <span aria-hidden className="ml-px inline-block h-3 w-1.5 bg-brand-main-300 align-middle" />
                        )}
                    </pre>
                ) : streaming ? (
                    <div className="flex items-center gap-2 text-brand-main-400">
                        Waiting for first token
                    </div>
                ) : (
                    <div className="text-brand-main-450">
                        {quickRunError ?? 'Run to see the response.'}
                    </div>
                )}
            </CardContent>

            {/* Footer: timings + trace link + copy */}
            <div
                className={cn(
                    'flex items-center gap-3 px-2.5 py-1.5 border-t border-[var(--es-edge)] text-[11px] text-brand-main-400',
                    status === 'idle' && !run?.text && 'opacity-0 pointer-events-none',
                )}
            >
                {status === 'aborted' && <span className="text-warning/80">stopped</span>}
                {run?.ttftMs !== undefined && (
                    <span className="inline-flex items-center gap-1 font-mono">
                        <Timer className="h-3 w-3" />
                        {run.ttftMs}ms first token
                    </span>
                )}
                {run?.durationMs !== undefined && (
                    <span className="font-mono">{(run.durationMs / 1000).toFixed(2)}s total</span>
                )}
                <span className="ml-auto inline-flex items-center gap-2">
                    {run?.traceId && (
                        <Link
                            to="/observability/traces"
                            search={(p: Record<string, unknown>) => ({
                                ...p,
                                trace: run.traceId,
                            })}
                            className="font-mono hover:text-brand-main-50 transition-colors"
                        >
                            trace {run.traceId.slice(0, 8)}...
                        </Link>
                    )}
                    {run?.text && !streaming && onAddToDataset && (
                        <button
                            type="button"
                            onClick={onAddToDataset}
                            className="p-0.5 rounded hover:text-brand-main-50 transition-colors"
                            title="Add this run to a dataset"
                        >
                            <Database className="h-3 w-3" />
                        </button>
                    )}
                    {run?.text && !streaming && (
                        <button
                            type="button"
                            onClick={copyOutput}
                            className="p-0.5 rounded hover:text-brand-main-50 transition-colors"
                            title="Copy output"
                        >
                            {copied ? (
                                <Check className="h-3 w-3 text-success" />
                            ) : (
                                <Copy className="h-3 w-3" />
                            )}
                        </button>
                    )}
                </span>
            </div>
        </Card>
    )
}
