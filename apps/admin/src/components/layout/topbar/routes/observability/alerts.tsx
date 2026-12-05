import { FloatingPanelContent } from '@/components/layout/shell/floating-panel'
import {
    LOCKED_KIND_PLAN,
    clearRefusedTargetKind,
    isAlertPlanRefusal,
    noteRefusedTargetKind,
    showAlertPlanError,
    useLockedTargetKinds,
} from '@/lib/alert-plan-error'
import { addAddresses } from '@/lib/alert-email-addresses'
import { EmailAddressInput, addressProblem } from '@/components/observability/alerts/email-address-input'
import { useState, useCallback, useEffect, useMemo } from 'react'
import { Check, ChevronDown } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { useSearch } from '@tanstack/react-router'
import { Button, toast } from '@everstack/ui/components'
import { ui } from '@everstack/ui'
import { type ActionGroup } from '@/components/layout/topbar/types'
import { PrimaryAction } from '@/components/layout/shell/toolbar-controls'
import { SEGMENTED_LIST_CLASS, SEGMENTED_TRIGGER_CLASS, SlidingTabsList } from '@/components/layout/shell/sliding-tabs'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import {
    useCreateAlertRule,
    useUpdateAlertRule,
    useCreateNotificationTarget,
    useUpdateNotificationTarget,
    useNotificationTargets,
    useOrganizationId,
    useAlertScoreNames,
} from '@/hooks/observability/use-alerts'
import { useScoreConfigs } from '@/hooks/evaluations/use-score-configs'
import {
    METRIC_GROUPS,
    aggregationsFor,
    defaultAggregation,
    describeMetric,
    parseScoreMetric,
    scoreKind,
    scoreMetricKey,
    type ScoreAggregation,
    type ScoreKind,
} from '@/components/observability/alerts/alert-metrics'
import { Iconify } from '@everstack/ui/icons'
import { useChannels, usePlatformChannels } from '@/hooks/deployments/use-channels'
import {
    AlertCategory,
    AlertSeverity,
    ComparisonOperator,
    NotificationTargetType,
} from '@/server/alerts'
import type { AlertRule, NotificationTarget } from '@/server/alerts'

const {
    Input,
    Label,
    Select,
    SelectContent,
    SelectGroup,
    SelectItem,
    SelectLabel,
    SelectTrigger,
    SelectValue,
    Sheet,
    SheetFooter,
    SheetHeader,
    SheetTitle,
    Switch,
    Tabs,
    TabsContent,
    TabsTrigger,
    Textarea,
    Popover,
    PopoverContent,
    PopoverTrigger,
    Command,
    CommandInput,
    CommandList,
    CommandEmpty,
    CommandGroup,
    CommandItem,
} = ui

// ─── Constants ───────────────────────────────────────────────────────

const PLATFORM_ICONS: Record<number, { icon: string; label: string }> = {
    1: { icon: 'simple-icons:discord', label: 'Discord' },
    2: { icon: 'simple-icons:slack', label: 'Slack' },
    3: { icon: 'simple-icons:telegram', label: 'Telegram' },
}

const OPERATORS = [
    { value: ComparisonOperator.GT, label: '>' },
    { value: ComparisonOperator.LT, label: '<' },
    { value: ComparisonOperator.GTE, label: '>=' },
    { value: ComparisonOperator.LTE, label: '<=' },
]

const DURATIONS = [
    { value: 60, label: '1 minute' },
    { value: 300, label: '5 minutes' },
    { value: 600, label: '10 minutes' },
    { value: 900, label: '15 minutes' },
    { value: 1800, label: '30 minutes' },
    { value: 3600, label: '1 hour' },
]

function targetTypeLabel(t: number): string {
    switch (t) {
        case NotificationTargetType.CHANNEL: return 'Channel'
        case NotificationTargetType.WEBHOOK: return 'Webhook'
        case NotificationTargetType.EMAIL: return 'Email'
        default: return 'Unknown'
    }
}

// ─── Target Multi-Select ────────────────────────────────────────────

export function TargetMultiSelect({
    targets,
    selected,
    onChange,
}: {
    targets: NotificationTarget[]
    selected: string[]
    onChange: (ids: string[]) => void
}) {
    const [open, setOpen] = useState(false)

    const toggle = (id: string) => {
        onChange(
            selected.includes(id)
                ? selected.filter(s => s !== id)
                : [...selected, id],
        )
    }

    const selectedNames = targets
        .filter(t => selected.includes(t.id))
        .map(t => t.name)

    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger asChild>
                <button
                    type="button"
                    className="w-full flex items-center justify-between bg-brand-main-900/60 border border-brand-main-600 rounded-md px-3 h-8 text-sm text-zinc-200 light:text-zinc-800 hover:border-brand-main-400 transition-colors"
                >
                    <span className="truncate">
                        {selectedNames.length === 0
                            ? 'Select targets...'
                            : selectedNames.length <= 2
                              ? selectedNames.join(', ')
                              : `${selectedNames.length} targets selected`}
                    </span>
                    <Iconify.Icon icon="lucide:chevrons-up-down" className="h-3.5 w-3.5 shrink-0 text-white/40 light:text-black/40 ml-2" />
                </button>
            </PopoverTrigger>
            <PopoverContent
                className="w-[var(--radix-popover-trigger-width)] p-1 bg-brand-main-900 border-brand-main-600"
                align="start"
            >
                {targets.map(t => (
                    <label
                        key={t.id}
                        className="flex items-center gap-2 px-2 py-1.5 rounded hover:bg-brand-main-800 cursor-pointer text-sm text-zinc-200 light:text-zinc-800"
                    >
                        <input
                            type="checkbox"
                            checked={selected.includes(t.id)}
                            onChange={() => toggle(t.id)}
                            className="accent-brand-secondary-500 h-3.5 w-3.5"
                        />
                        <span className="truncate flex-1">{t.name}</span>
                        <span className="text-[10px] text-white/30 light:text-black/30 shrink-0">
                            {targetTypeLabel(t.targetType)}
                        </span>
                    </label>
                ))}
            </PopoverContent>
        </Popover>
    )
}

const SELECT_TRIGGER = 'w-full bg-brand-main-900/60 border-brand-main-600 text-zinc-200 light:text-zinc-800 h-8 text-sm'
const SELECT_CONTENT = 'bg-brand-main-900 border-brand-main-600 text-zinc-200 light:text-zinc-800'
const INPUT_CLASS = 'w-full bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 h-8 text-sm'

/** Target kinds in the order the picker offers them: email works on every plan. */
const TARGET_KINDS = [
    { type: NotificationTargetType.EMAIL, label: 'Email' },
    { type: NotificationTargetType.WEBHOOK, label: 'Webhook' },
    { type: NotificationTargetType.CHANNEL, label: 'Channel (Slack/Discord/Telegram)' },
] as const

/** A quiet mark naming the plan a locked kind needs. */
function PlanBadge({ plan }: { plan: string }) {
    return (
        <span className="rounded border border-brand-main-500 px-1 py-px text-[10px] leading-none font-medium text-brand-main-300">
            {plan}
        </span>
    )
}

// ─── Score metric ───────────────────────────────────────────────────

type MetricSource = 'traffic' | 'score'

type ScoreOption = { name: string; kind?: ScoreKind; detail: string }

const COMMAND_GROUP =
    'p-0 pb-1 [&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:pt-2 [&_[cmdk-group-heading]]:pb-1 [&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:font-normal [&_[cmdk-group-heading]]:text-brand-main-400'
const COMMAND_ITEM =
    'h-8 gap-2 rounded-md px-2.5 py-0 text-sm text-brand-main-100 data-[selected=true]:bg-[var(--es-press)] data-[selected=true]:text-brand-main-50'

/**
 * The score a rule watches and how its values are combined. Names come from
 * the scores the tenant reported in the last 30 days and its score configs;
 * any other name can be typed, for a score the tenant's code will send.
 * Mounted only while "Score" is chosen, so the lookups run only then.
 */
function ScoreMetricFields({
    name,
    aggregation,
    onName,
    onAggregation,
}: {
    name: string
    aggregation: ScoreAggregation
    onName: (name: string) => void
    onAggregation: (aggregation: ScoreAggregation) => void
}) {
    const [open, setOpen] = useState(false)
    const [query, setQuery] = useState('')
    const reported = useAlertScoreNames()
    const configs = useScoreConfigs()

    const options = useMemo(() => {
        const byName = new Map<string, ScoreOption>()
        for (const n of reported.data ?? []) {
            byName.set(n.name, {
                name: n.name,
                kind: scoreKind(n.dataType),
                detail: `${Number(n.count).toLocaleString()} in 30 days`,
            })
        }
        for (const c of configs.data ?? []) {
            if (c.isArchived || byName.has(c.name)) continue
            byName.set(c.name, { name: c.name, kind: scoreKind(c.dataType), detail: 'Score config' })
        }
        return [...byName.values()]
    }, [reported.data, configs.data])

    const kind = options.find(o => o.name === name.trim())?.kind
    const choices = aggregationsFor(kind)
    // A score's kind can rule out the aggregation in hand (an edited rule,
    // or a name typed before the lookups landed); move to one that fits.
    useEffect(() => {
        if (!choices.some(c => c.value === aggregation)) onAggregation(defaultAggregation(kind))
    }, [kind, aggregation, choices, onAggregation])

    const typed = query.trim()
    const pick = (value: string) => {
        onName(value)
        setOpen(false)
        setQuery('')
    }
    const loading = reported.isLoading || configs.isLoading

    return (
        <div className="grid grid-cols-[1fr_150px] gap-2">
            <Popover open={open} onOpenChange={setOpen}>
                <PopoverTrigger asChild>
                    <button
                        type="button"
                        aria-label="Score"
                        className={cn(
                            SELECT_TRIGGER,
                            'flex items-center gap-2 rounded-md border px-3 text-left outline-none focus-visible:ring-2 focus-visible:ring-brand-secondary-500/50',
                        )}
                    >
                        <span className={cn('min-w-0 flex-1 truncate', !name && 'text-white/40 light:text-black/40')}>
                            {name || 'Pick or type a score'}
                        </span>
                        <ChevronDown className="size-3.5 shrink-0 opacity-60" />
                    </button>
                </PopoverTrigger>
                <PopoverContent
                    align="start"
                    sideOffset={6}
                    className="es-floating w-[var(--radix-popover-trigger-width)] min-w-72 overflow-hidden rounded-xl border-0 p-0 text-brand-main-50"
                >
                    <Command className="rounded-none bg-transparent text-brand-main-50">
                        <CommandInput
                            value={query}
                            onValueChange={setQuery}
                            placeholder="Search or type a score name"
                            className="h-10 py-0 text-sm placeholder:text-brand-main-400"
                        />
                        <CommandList className="max-h-72 scroll-py-1 px-1 py-1">
                            {loading ? (
                                <p className="py-6 text-center text-sm text-brand-main-400">Loading scores…</p>
                            ) : (
                                !typed && (
                                    <CommandEmpty className="px-3 py-6 text-center text-sm text-brand-main-400">
                                        No scores in the last 30 days. Type a name to watch one your code will send.
                                    </CommandEmpty>
                                )
                            )}
                            {typed && !options.some(o => o.name === typed) && (
                                <CommandGroup className={COMMAND_GROUP} forceMount>
                                    <CommandItem value={`use ${typed}`} onSelect={() => pick(typed)} className={COMMAND_ITEM} forceMount>
                                        <span className="min-w-0 flex-1 truncate">
                                            Use <span className="font-medium">“{typed}”</span>
                                        </span>
                                        <span className="shrink-0 text-xs text-brand-main-400">not reported yet</span>
                                    </CommandItem>
                                </CommandGroup>
                            )}
                            {options.length > 0 && (
                                <CommandGroup heading="Your scores" className={COMMAND_GROUP}>
                                    {options.map(o => (
                                        <CommandItem key={o.name} value={o.name} onSelect={() => pick(o.name)} className={COMMAND_ITEM}>
                                            <span className="min-w-0 flex-1 truncate">{o.name}</span>
                                            <span className="shrink-0 text-xs text-brand-main-400">{o.detail}</span>
                                            {o.name === name && <Check className="size-3.5 shrink-0" />}
                                        </CommandItem>
                                    ))}
                                </CommandGroup>
                            )}
                        </CommandList>
                    </Command>
                </PopoverContent>
            </Popover>
            <Select value={aggregation} onValueChange={v => onAggregation(v as ScoreAggregation)}>
                <SelectTrigger className={SELECT_TRIGGER} aria-label="Aggregation">
                    <SelectValue />
                </SelectTrigger>
                <SelectContent className={SELECT_CONTENT}>
                    {choices.map(c => (
                        <SelectItem key={c.value} value={c.value}>{c.label}</SelectItem>
                    ))}
                </SelectContent>
            </Select>
        </div>
    )
}

// ─── Alert Rule Sheet (Create / Edit) ────────────────────────────────

type AlertRuleSheetProps = {
    open: boolean
    onOpenChange: (open: boolean) => void
    mode: 'create' | 'edit'
    rule?: AlertRule
}

export function AlertRuleSheet({ open, onOpenChange, mode, rule }: AlertRuleSheetProps) {
    const createRule = useCreateAlertRule()
    const updateRule = useUpdateAlertRule()
    const { data: targets } = useNotificationTargets()

    const [activeTab, setActiveTab] = useState('condition')
    const [name, setName] = useState('')
    const [description, setDescription] = useState('')
    const [severity, setSeverity] = useState<number>(AlertSeverity.WARNING)
    const [metricSource, setMetricSource] = useState<MetricSource>('traffic')
    const [metric, setMetric] = useState('error_rate')
    const [scoreName, setScoreName] = useState('')
    const [scoreAggregation, setScoreAggregation] = useState<ScoreAggregation>('avg')
    const [operator, setOperator] = useState<number>(ComparisonOperator.GT)
    const [threshold, setThreshold] = useState('5')
    const [durationSeconds, setDurationSeconds] = useState(300)
    const [enabled, setEnabled] = useState(true)
    const [selectedTargets, setSelectedTargets] = useState<string[]>([])
    const [filterModel, setFilterModel] = useState('')
    const [filterProvider, setFilterProvider] = useState('')
    const [filterEnvironment, setFilterEnvironment] = useState('')

    const ruleMetric = metricSource === 'score' ? scoreMetricKey({ aggregation: scoreAggregation, name: scoreName }) : metric
    const metricWords = metricSource === 'score' && !scoreName.trim() ? { label: 'a score', unit: '' } : describeMetric(ruleMetric)

    const mutation = mode === 'edit' ? updateRule : createRule
    const isPending = mutation.isPending

    // Hydrate form when editing
    useEffect(() => {
        if (mode === 'edit' && rule && open) {
            setName(rule.name)
            setDescription(rule.description ?? '')
            setSeverity(rule.severity)
            const score = parseScoreMetric(rule.metric)
            setMetricSource(score ? 'score' : 'traffic')
            setMetric(score ? 'error_rate' : rule.metric)
            setScoreName(score?.name ?? '')
            setScoreAggregation(score?.aggregation ?? 'avg')
            setOperator(rule.operator)
            setThreshold(String(rule.threshold))
            setDurationSeconds(rule.durationSeconds)
            setEnabled(rule.enabled)
            setSelectedTargets(rule.targetIds ?? [])
            const filters = rule.filters as Record<string, string> | undefined
            setFilterModel(filters?.model ?? '')
            setFilterProvider(filters?.provider ?? '')
            setFilterEnvironment(filters?.environment ?? '')
            setActiveTab('condition')
        }
    }, [mode, rule, open])

    const handleClose = useCallback(() => {
        setActiveTab('condition')
        setName('')
        setDescription('')
        setSeverity(AlertSeverity.WARNING)
        setMetricSource('traffic')
        setMetric('error_rate')
        setScoreName('')
        setScoreAggregation('avg')
        setOperator(ComparisonOperator.GT)
        setThreshold('5')
        setDurationSeconds(300)
        setEnabled(true)
        setSelectedTargets([])
        setFilterModel('')
        setFilterProvider('')
        setFilterEnvironment('')
        onOpenChange(false)
    }, [onOpenChange])

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault()
        if (metricSource === 'score' && !scoreName.trim()) {
            setActiveTab('condition')
            toast.error('Pick or type the score to watch')
            return
        }
        // Scope narrows traffic metrics only; score rules read every score by name.
        const filters: Record<string, string> = {}
        if (metricSource === 'traffic') {
            if (filterModel.trim()) filters.model = filterModel.trim()
            if (filterProvider.trim()) filters.provider = filterProvider.trim()
            if (filterEnvironment.trim()) filters.environment = filterEnvironment.trim()
        }

        try {
            if (mode === 'edit' && rule) {
                await updateRule.mutateAsync({
                    id: rule.id,
                    name,
                    description,
                    // A built-in keeps its category; rules written here are custom.
                    category: rule.builtinKey ? rule.category : AlertCategory.CUSTOM,
                    severity,
                    metric: ruleMetric,
                    operator,
                    threshold: parseFloat(threshold),
                    durationSeconds,
                    enabled,
                    targetIds: selectedTargets,
                    filters: Object.keys(filters).length > 0 ? filters : undefined,
                })
                toast.success('Alert rule updated successfully')
            } else {
                await createRule.mutateAsync({
                    name,
                    description,
                    category: AlertCategory.CUSTOM,
                    severity,
                    metric: ruleMetric,
                    operator,
                    threshold: parseFloat(threshold),
                    durationSeconds,
                    enabled,
                    targetIds: selectedTargets,
                    filters: Object.keys(filters).length > 0 ? filters : undefined,
                })
                toast.success('Alert rule created successfully')
            }
            handleClose()
        } catch (error) {
            if (showAlertPlanError(error, 'rule')) return
            toast.error(mode === 'edit' ? 'Failed to update alert rule' : 'Failed to create alert rule')
        }
    }

    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <FloatingPanelContent side="right" className="min-w-[520px]">
                <SheetHeader>
                    <SheetTitle>{mode === 'edit' ? 'Edit Alert Rule' : 'Create Alert Rule'}</SheetTitle>
                </SheetHeader>

                {mutation.error && (
                    <div className="rounded-lg border border-danger-border bg-danger-surface p-3 text-sm text-danger mx-4">
                        {(mutation.error as Error).message}
                    </div>
                )}

                <form onSubmit={handleSubmit} className="flex-1 flex flex-col min-h-0">
                    <Tabs value={activeTab} onValueChange={setActiveTab} className="flex-1 flex flex-col min-h-0">
                        <SlidingTabsList className={`mt-2 ml-4 ${SEGMENTED_LIST_CLASS}`}>
                            <TabsTrigger value="condition" className={SEGMENTED_TRIGGER_CLASS}>Condition</TabsTrigger>
                            <TabsTrigger value="settings" className={SEGMENTED_TRIGGER_CLASS}>Settings</TabsTrigger>
                            <TabsTrigger value="notify" className={SEGMENTED_TRIGGER_CLASS}>Notify</TabsTrigger>
                        </SlidingTabsList>

                        <div className="flex-1 overflow-y-auto scrollbar-macos pb-10 px-4">
                            {/* ─── Tab 1: Condition ─── */}
                            <TabsContent value="condition" className="space-y-6 mt-0">
                                <div className="space-y-4 pt-4">
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Metric</Label>
                                        <Tabs value={metricSource} onValueChange={v => setMetricSource(v as MetricSource)}>
                                            <SlidingTabsList className={SEGMENTED_LIST_CLASS}>
                                                <TabsTrigger value="traffic" className={SEGMENTED_TRIGGER_CLASS}>Traffic</TabsTrigger>
                                                <TabsTrigger value="score" className={SEGMENTED_TRIGGER_CLASS}>Score</TabsTrigger>
                                            </SlidingTabsList>
                                        </Tabs>
                                        {metricSource === 'traffic' ? (
                                            <Select value={metric} onValueChange={setMetric}>
                                                <SelectTrigger className={SELECT_TRIGGER}>
                                                    <SelectValue />
                                                </SelectTrigger>
                                                <SelectContent className={SELECT_CONTENT}>
                                                    {METRIC_GROUPS.map(group => (
                                                        <SelectGroup key={group.label}>
                                                            <SelectLabel className="text-white/40 light:text-black/40 text-[10px] uppercase tracking-wider">{group.label}</SelectLabel>
                                                            {group.metrics.map(m => (
                                                                <SelectItem key={m.value} value={m.value}>
                                                                    {m.label}
                                                                    <span className="ml-1.5 text-white/30 light:text-black/30 text-[10px]">({m.unit})</span>
                                                                </SelectItem>
                                                            ))}
                                                        </SelectGroup>
                                                    ))}
                                                </SelectContent>
                                            </Select>
                                        ) : (
                                            <ScoreMetricFields
                                                name={scoreName}
                                                aggregation={scoreAggregation}
                                                onName={setScoreName}
                                                onAggregation={setScoreAggregation}
                                            />
                                        )}
                                    </div>

                                    <div className="grid grid-cols-2 gap-4">
                                        <div className="space-y-2">
                                            <Label className="text-white light:text-brand-main-50 font-medium">Operator</Label>
                                            <Select value={String(operator)} onValueChange={v => setOperator(Number(v))}>
                                                <SelectTrigger className={SELECT_TRIGGER}>
                                                    <SelectValue />
                                                </SelectTrigger>
                                                <SelectContent className={SELECT_CONTENT}>
                                                    {OPERATORS.map(o => (
                                                        <SelectItem key={o.value} value={String(o.value)}>{o.label}</SelectItem>
                                                    ))}
                                                </SelectContent>
                                            </Select>
                                        </div>
                                        <div className="space-y-2">
                                            <Label className="text-white light:text-brand-main-50 font-medium">
                                                Threshold
                                                {metricWords.unit && (
                                                    <span className="ml-1 text-white/30 light:text-black/30 font-normal text-xs">({metricWords.unit})</span>
                                                )}
                                            </Label>
                                            <Input
                                                type="number"
                                                step="any"
                                                value={threshold}
                                                onChange={e => setThreshold(e.target.value)}
                                                className={INPUT_CLASS}
                                                required
                                            />
                                        </div>
                                    </div>

                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Evaluation Window</Label>
                                        <Select value={String(durationSeconds)} onValueChange={v => setDurationSeconds(Number(v))}>
                                            <SelectTrigger className={SELECT_TRIGGER}>
                                                <SelectValue />
                                            </SelectTrigger>
                                            <SelectContent className={SELECT_CONTENT}>
                                                {DURATIONS.map(d => (
                                                    <SelectItem key={d.value} value={String(d.value)}>{d.label}</SelectItem>
                                                ))}
                                            </SelectContent>
                                        </Select>
                                    </div>

                                    {/* Condition preview */}
                                    <div className="rounded-lg border border-brand-main-600/30 bg-brand-main-800/20 px-3 py-2.5">
                                        <p className="text-xs text-white/40 light:text-black/40 mb-1">Preview</p>
                                        <p className="text-sm text-white light:text-brand-main-50 font-mono">
                                            Alert when{' '}
                                            <span className="text-brand-secondary-300">{metricWords.label}</span>
                                            {' '}{OPERATORS.find(o => o.value === operator)?.label ?? '>'}{' '}
                                            <span className="text-brand-secondary-300">{threshold || '...'}</span>
                                            {metricWords.unit && <span className="text-white/40 light:text-black/40"> {metricWords.unit}</span>}
                                            {' '}over{' '}
                                            <span className="text-brand-secondary-300">{DURATIONS.find(d => d.value === durationSeconds)?.label ?? '...'}</span>
                                        </p>
                                    </div>

                                    {/* Dimension filters: traffic metrics only */}
                                    {metricSource === 'traffic' && (
                                    <div className="space-y-3">
                                        <div className="flex items-center gap-2">
                                            <Label className="text-white light:text-brand-main-50 font-medium">Scope</Label>
                                            <span className="text-[10px] text-white/30 light:text-black/30 uppercase tracking-wider">optional</span>
                                        </div>
                                        <p className="text-xs text-white/40 light:text-black/40 -mt-1">Narrow this alert to specific models, providers, or environments.</p>
                                        <div className="space-y-2">
                                            <Label className="text-white/60 light:text-black/60 text-xs">Model</Label>
                                            <Input
                                                value={filterModel}
                                                onChange={e => setFilterModel(e.target.value)}
                                                placeholder="e.g. gpt-4o, claude-sonnet-4-20250514"
                                                className={INPUT_CLASS}
                                            />
                                        </div>
                                        <div className="space-y-2">
                                            <Label className="text-white/60 light:text-black/60 text-xs">Provider</Label>
                                            <Input
                                                value={filterProvider}
                                                onChange={e => setFilterProvider(e.target.value)}
                                                placeholder="e.g. openai, anthropic"
                                                className={INPUT_CLASS}
                                            />
                                        </div>
                                        <div className="space-y-2">
                                            <Label className="text-white/60 light:text-black/60 text-xs">Environment</Label>
                                            <Input
                                                value={filterEnvironment}
                                                onChange={e => setFilterEnvironment(e.target.value)}
                                                placeholder="e.g. production, staging"
                                                className={INPUT_CLASS}
                                            />
                                        </div>
                                    </div>
                                    )}
                                </div>
                            </TabsContent>

                            {/* ─── Tab 2: Settings ─── */}
                            <TabsContent value="settings" className="space-y-6 mt-0">
                                <div className="space-y-4 pt-4">
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Name</Label>
                                        <Input
                                            value={name}
                                            onChange={e => setName(e.target.value)}
                                            placeholder="High Error Rate on GPT-4"
                                            className={INPUT_CLASS}
                                            required
                                        />
                                    </div>
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Description</Label>
                                        <Textarea
                                            value={description}
                                            onChange={(e: React.ChangeEvent<HTMLTextAreaElement>) => setDescription(e.target.value)}
                                            placeholder="Fires when the error rate exceeds the threshold over the evaluation window"
                                            rows={3}
                                            className="w-full bg-brand-main-700 border-brand-main-500 text-white light:text-brand-main-50 text-sm"
                                        />
                                    </div>
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Severity</Label>
                                        <Select value={String(severity)} onValueChange={v => setSeverity(Number(v))}>
                                            <SelectTrigger className={SELECT_TRIGGER}>
                                                <SelectValue />
                                            </SelectTrigger>
                                            <SelectContent className={SELECT_CONTENT}>
                                                <SelectItem value={String(AlertSeverity.CRITICAL)}>Critical</SelectItem>
                                                <SelectItem value={String(AlertSeverity.WARNING)}>Warning</SelectItem>
                                                <SelectItem value={String(AlertSeverity.INFO)}>Info</SelectItem>
                                            </SelectContent>
                                        </Select>
                                    </div>
                                    <div className="flex items-center gap-2 pt-2">
                                        <Switch checked={enabled} onCheckedChange={setEnabled} />
                                        <Label className="text-white light:text-brand-main-50 font-medium">Enabled</Label>
                                    </div>
                                </div>
                            </TabsContent>

                            {/* ─── Tab 3: Notify ─── */}
                            <TabsContent value="notify" className="space-y-6 mt-0">
                                <div className="space-y-4 pt-4">
                                    {targets && targets.length > 0 ? (
                                        <div className="space-y-3">
                                            <Label className="text-white light:text-brand-main-50 font-medium">Notification Targets</Label>
                                            <p className="text-xs text-white/40 light:text-black/40">Select which targets should receive notifications when this alert fires.</p>
                                            <TargetMultiSelect
                                                targets={targets}
                                                selected={selectedTargets}
                                                onChange={setSelectedTargets}
                                            />
                                        </div>
                                    ) : (
                                        <div className="rounded-lg border border-brand-main-700 bg-brand-main-900/40 p-6 text-center">
                                            <p className="text-sm text-white/50 light:text-black/50">No notification targets configured yet.</p>
                                            <p className="text-xs text-white/30 light:text-black/30 mt-1">Create a target in the Targets tab to receive alert notifications.</p>
                                        </div>
                                    )}
                                </div>
                            </TabsContent>
                        </div>
                    </Tabs>

                    <SheetFooter className="flex items-center justify-center px-6 py-2 mt-auto w-full">
                        <div className="flex items-center justify-end gap-2 w-full">
                            <Button
                                type="button"
                                variant="outline"
                                onClick={handleClose}
                                className="text-white light:text-brand-main-50 w-1/2 hover:bg-brand-main-800"
                            >
                                Cancel
                            </Button>
                            <Button
                                type="submit"
                                className="w-1/2"
                                disabled={isPending || !name}
                            >
                                {isPending
                                    ? (mode === 'edit' ? 'Saving...' : 'Creating...')
                                    : (mode === 'edit' ? 'Save Changes' : 'Create Rule')}
                            </Button>
                        </div>
                    </SheetFooter>
                </form>
            </FloatingPanelContent>
        </Sheet>
    )
}

// ─── Notification Target Sheet (Create / Edit) ──────────────────────

type NotificationTargetSheetProps = {
    open: boolean
    onOpenChange: (open: boolean) => void
    mode: 'create' | 'edit'
    target?: NotificationTarget
}

export function NotificationTargetSheet({ open, onOpenChange, mode, target }: NotificationTargetSheetProps) {
    const createTarget = useCreateNotificationTarget()
    const updateTarget = useUpdateNotificationTarget()
    const { data: channels } = useChannels()

    const orgId = useOrganizationId()
    const lockedKinds = useLockedTargetKinds(orgId)

    const [name, setName] = useState('')
    // Email is on every plan, so a new target starts there.
    const [targetType, setTargetType] = useState<number>(NotificationTargetType.EMAIL)
    const [channelConfigId, setChannelConfigId] = useState('')
    const [emailAddresses, setEmailAddresses] = useState<string[]>([])
    const [emailDraft, setEmailDraft] = useState('')

    const { data: platformChannels, isLoading: platformChannelsLoading } = usePlatformChannels(channelConfigId)
    const [platformChannelRef, setPlatformChannelRef] = useState('')
    const [webhookUrl, setWebhookUrl] = useState('')

    // Clear platform channel ref when channel config changes (so stale IDs from another platform don't persist)
    const handleChannelConfigChange = useCallback((id: string) => {
        setChannelConfigId(id)
        setPlatformChannelRef('')
    }, [])
    const [minSeverity, setMinSeverity] = useState<number>(AlertSeverity.WARNING)
    const [enabled, setEnabled] = useState(true)

    const mutation = mode === 'edit' ? updateTarget : createTarget
    const isPending = mutation.isPending

    // Hydrate form when editing
    useEffect(() => {
        if (mode === 'edit' && target && open) {
            setName(target.name)
            setTargetType(target.targetType)
            setChannelConfigId(target.channelConfigId ?? '')
            setPlatformChannelRef(target.platformChannelRef ?? '')
            setWebhookUrl(target.webhookUrl ?? '')
            setEmailAddresses(target.emailAddresses ?? [])
            setEmailDraft('')
            setMinSeverity(target.minSeverity)
            setEnabled(target.enabled)
        }
    }, [mode, target, open])

    const handleClose = useCallback(() => {
        setName('')
        setTargetType(NotificationTargetType.EMAIL)
        setChannelConfigId('')
        setPlatformChannelRef('')
        setWebhookUrl('')
        setEmailAddresses([])
        setEmailDraft('')
        setMinSeverity(AlertSeverity.WARNING)
        setEnabled(true)
        createTarget.reset()
        updateTarget.reset()
        onOpenChange(false)
    }, [onOpenChange, createTarget, updateTarget])

    const isEmail = targetType === NotificationTargetType.EMAIL

    const handleSubmit = async (e: React.FormEvent) => {
        e.preventDefault()
        let addresses: string[] | undefined
        if (isEmail) {
            // Text still in the address field counts, as if Enter was pressed.
            const result = addAddresses(emailAddresses, emailDraft)
            const problem = addressProblem(result)
            if (problem) {
                toast.error(problem)
                return
            }
            if (result.addresses.length === 0) {
                toast.error('Add at least one email address.')
                return
            }
            setEmailAddresses(result.addresses)
            setEmailDraft('')
            addresses = result.addresses
        }
        try {
            if (mode === 'edit' && target) {
                await updateTarget.mutateAsync({
                    id: target.id,
                    name,
                    targetType,
                    channelConfigId: targetType === NotificationTargetType.CHANNEL ? channelConfigId : undefined,
                    platformChannelRef: targetType === NotificationTargetType.CHANNEL && platformChannelRef ? platformChannelRef : undefined,
                    webhookUrl: targetType === NotificationTargetType.WEBHOOK ? webhookUrl : undefined,
                    emailAddresses: addresses,
                    minSeverity,
                    enabled,
                })
                toast.success('Notification target updated successfully')
            } else {
                await createTarget.mutateAsync({
                    name,
                    targetType,
                    channelConfigId: targetType === NotificationTargetType.CHANNEL ? channelConfigId : undefined,
                    platformChannelRef: targetType === NotificationTargetType.CHANNEL && platformChannelRef ? platformChannelRef : undefined,
                    webhookUrl: targetType === NotificationTargetType.WEBHOOK ? webhookUrl : undefined,
                    emailAddresses: addresses,
                    minSeverity,
                    enabled,
                })
                toast.success('Notification target created successfully')
            }
            clearRefusedTargetKind(targetType, orgId)
            handleClose()
        } catch (error) {
            // Updates are checked against the plan too: the kind on every save,
            // the address count whenever addresses are sent.
            noteRefusedTargetKind(error, targetType, NotificationTargetType.EMAIL, orgId)
            if (showAlertPlanError(error, 'target')) return
            toast.error(mode === 'edit' ? 'Failed to update notification target' : 'Failed to create notification target')
        }
    }

    return (
        <Sheet open={open} onOpenChange={onOpenChange}>
            <FloatingPanelContent compact>
                <SheetHeader>
                    <SheetTitle>{mode === 'edit' ? 'Edit Notification Target' : 'Create Notification Target'}</SheetTitle>
                </SheetHeader>

                {/* A plan refusal already has its toast with the link to plans. */}
                {mutation.error && !isAlertPlanRefusal(mutation.error, 'target') && (
                    <div className="rounded-lg border border-danger-border bg-danger-surface p-3 text-sm text-danger mx-4">
                        {(mutation.error as Error).message}
                    </div>
                )}

                <form onSubmit={handleSubmit} className="flex-1 flex flex-col min-h-0">
                    <div className="flex-1 overflow-y-auto scrollbar-macos pb-10 px-4">
                        <div className="space-y-4 pt-4">
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Name</Label>
                                <Input
                                    value={name}
                                    onChange={e => setName(e.target.value)}
                                    placeholder={isEmail ? 'On-call email' : targetType === NotificationTargetType.WEBHOOK ? 'Incident webhook' : 'Slack alerts'}
                                    className={INPUT_CLASS}
                                    required
                                />
                            </div>
                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Type</Label>
                                <Select value={String(targetType)} onValueChange={v => setTargetType(Number(v))}>
                                    <SelectTrigger className={SELECT_TRIGGER}>
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className={SELECT_CONTENT}>
                                        {TARGET_KINDS.map(kind => (
                                            <SelectItem key={kind.type} value={String(kind.type)}>
                                                <span className="inline-flex items-center gap-2">
                                                    {kind.label}
                                                    {lockedKinds.has(kind.type) && <PlanBadge plan={LOCKED_KIND_PLAN} />}
                                                </span>
                                            </SelectItem>
                                        ))}
                                    </SelectContent>
                                </Select>
                                {lockedKinds.has(targetType) && (
                                    <p className="text-xs text-white/40 light:text-brand-main-400">
                                        Your plan does not include this kind. Email works on every plan.
                                    </p>
                                )}
                            </div>

                            {isEmail && (
                                <div className="space-y-2">
                                    <Label htmlFor="target-email-addresses" className="text-white light:text-brand-main-50 font-medium">Send to</Label>
                                    <EmailAddressInput
                                        id="target-email-addresses"
                                        addresses={emailAddresses}
                                        onChange={setEmailAddresses}
                                        draft={emailDraft}
                                        onDraftChange={setEmailDraft}
                                        disabled={isPending}
                                    />
                                </div>
                            )}

                            {targetType === NotificationTargetType.CHANNEL && (
                                <>
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Channel Config</Label>
                                        <Select value={channelConfigId} onValueChange={handleChannelConfigChange}>
                                            <SelectTrigger className={SELECT_TRIGGER}>
                                                <SelectValue placeholder="Select a channel..." />
                                            </SelectTrigger>
                                            <SelectContent className={SELECT_CONTENT}>
                                                {channels?.map(ch => {
                                                    const plat = ch.platform ? PLATFORM_ICONS[ch.platform] : undefined
                                                    return (
                                                        <SelectItem key={ch.id} value={ch.id}>
                                                            <span className="inline-flex items-center gap-1.5">
                                                                {plat && <Iconify.Icon icon={plat.icon} className="h-3.5 w-3.5 shrink-0" />}
                                                                {ch.name}
                                                            </span>
                                                        </SelectItem>
                                                    )
                                                })}
                                            </SelectContent>
                                        </Select>
                                    </div>
                                    <div className="space-y-2">
                                        <Label className="text-white light:text-brand-main-50 font-medium">Platform Channel/Room</Label>
                                        {platformChannels && platformChannels.length > 0 ? (
                                            <Select value={platformChannelRef} onValueChange={setPlatformChannelRef}>
                                                <SelectTrigger className={SELECT_TRIGGER}>
                                                    <SelectValue placeholder="Select a channel..." />
                                                </SelectTrigger>
                                                <SelectContent className={SELECT_CONTENT}>
                                                    {platformChannels.map(ch => (
                                                        <SelectItem key={ch.id} value={ch.id}>
                                                            <span className="inline-flex items-center gap-1.5">
                                                                {ch.name}
                                                                <span className="text-white/30 light:text-black/30 text-[10px]">({ch.type})</span>
                                                            </span>
                                                        </SelectItem>
                                                    ))}
                                                </SelectContent>
                                            </Select>
                                        ) : platformChannelsLoading && channelConfigId ? (
                                            <Input
                                                value=""
                                                disabled
                                                placeholder="Loading channels..."
                                                className={INPUT_CLASS}
                                            />
                                        ) : (
                                            <Input
                                                value={platformChannelRef}
                                                onChange={e => setPlatformChannelRef(e.target.value)}
                                                placeholder="e.g. #alerts or channel ID"
                                                className={INPUT_CLASS}
                                                required
                                            />
                                        )}
                                        <p className="text-xs text-white/30 light:text-black/30">
                                            {platformChannels && platformChannels.length > 0
                                                ? 'Select the channel to send alert notifications to.'
                                                : 'The Slack channel name, Discord channel ID, or Telegram chat ID to send alerts to.'}
                                        </p>
                                    </div>
                                </>
                            )}

                            {targetType === NotificationTargetType.WEBHOOK && (
                                <div className="space-y-2">
                                    <Label className="text-white light:text-brand-main-50 font-medium">Webhook URL</Label>
                                    <Input
                                        type="url"
                                        value={webhookUrl}
                                        onChange={e => setWebhookUrl(e.target.value)}
                                        placeholder="https://hooks.example.com/alerts"
                                        className={INPUT_CLASS}
                                        required
                                    />
                                </div>
                            )}

                            <div className="space-y-2">
                                <Label className="text-white light:text-brand-main-50 font-medium">Minimum Severity</Label>
                                <Select value={String(minSeverity)} onValueChange={v => setMinSeverity(Number(v))}>
                                    <SelectTrigger className={SELECT_TRIGGER}>
                                        <SelectValue />
                                    </SelectTrigger>
                                    <SelectContent className={SELECT_CONTENT}>
                                        <SelectItem value={String(AlertSeverity.CRITICAL)}>Critical only</SelectItem>
                                        <SelectItem value={String(AlertSeverity.WARNING)}>Warning and above</SelectItem>
                                        <SelectItem value={String(AlertSeverity.INFO)}>All (info and above)</SelectItem>
                                    </SelectContent>
                                </Select>
                                <p className="text-xs text-white/30 light:text-black/30">Only alerts at or above this severity will be sent to this target.</p>
                            </div>

                            <div className="flex items-center gap-2 pt-2">
                                <Switch checked={enabled} onCheckedChange={setEnabled} />
                                <Label className="text-white light:text-brand-main-50 font-medium">Enabled</Label>
                            </div>
                        </div>
                    </div>

                    <SheetFooter className="flex items-center justify-center px-6 py-2 mt-auto w-full">
                        <div className="flex items-center justify-end gap-2 w-full">
                            <Button
                                type="button"
                                variant="outline"
                                onClick={handleClose}
                                className="text-white light:text-brand-main-50 w-1/2 hover:bg-brand-main-800"
                            >
                                Cancel
                            </Button>
                            <Button
                                type="submit"
                                className="w-1/2"
                                disabled={isPending || !name || (isEmail && emailAddresses.length === 0 && !emailDraft.trim())}
                            >
                                {isPending
                                    ? (mode ==='edit' ? 'Saving...' : 'Creating...')
                                    : (mode === 'edit' ? 'Save Changes' : 'Create Target')}
                            </Button>
                        </div>
                    </SheetFooter>
                </form>
            </FloatingPanelContent>
        </Sheet>
    )
}

// ─── Topbar Action Button (switches based on active tab) ─────────────

function AlertsActionButton() {
    const gate = useFeatureGate(FeatureKey.ALERTS)
    const search = useSearch({ strict: false }) as { tab?: string }
    const activeTab = search.tab ?? 'rules'

    const [ruleSheetOpen, setRuleSheetOpen] = useState(false)
    const [targetSheetOpen, setTargetSheetOpen] = useState(false)

    if (gate.isBlocked) return null

    if (activeTab === 'targets') {
        return (
            <>
                <PrimaryAction label="Create target" className="h-7" onClick={() => setTargetSheetOpen(true)} />
                <NotificationTargetSheet mode="create" open={targetSheetOpen} onOpenChange={setTargetSheetOpen} />
            </>
        )
    }

    return (
        <>
            <PrimaryAction label="Create alert rule" className="h-7" onClick={() => setRuleSheetOpen(true)} />
            <AlertRuleSheet mode="create" open={ruleSheetOpen} onOpenChange={setRuleSheetOpen} />
        </>
    )
}

export const ObservabilityAlertsActions: ActionGroup[] = [
    {
        title: 'Alerts',
        actions: [
            {
                type: 'custom',
                key: 'alerts-action',
                label: 'Alerts Action',
                component: AlertsActionButton,
            },
        ],
    },
]
