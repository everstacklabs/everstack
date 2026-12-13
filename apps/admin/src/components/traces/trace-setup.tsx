/**
 * Trace setup: how traces from the tenant's app are read and shown. One menu
 * in the tab row (custom columns, attribute mappings, kind rules, and the
 * operational-traces switch) and one dialog with a tab for each list.
 *
 * Each list keeps its own API and wire values; only the labels are friendlier
 * (a column's "bool" type reads "Yes / no", "attribute_path" reads "Span
 * attribute"). Column keys are derived from the label, as on Logs.
 */
import { SlidingMark } from '@/components/layout/shell/sliding-tabs'
import { useMemo, useRef, useState, type ReactNode } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { ArrowRight, Columns3, Eye, Plus, Shuffle, SlidersHorizontal, Tags, Trash2, X } from 'lucide-react'
import { cn } from '@everstack/utils/functions/cn'
import { Route } from '@/routes/observability/traces'
import { QUIET_ICON_BUTTON } from './saved-views'
import { columnKey } from '@/components/logs/log-column-manager'
import {
    listCustomColumns,
    upsertCustomColumn,
    deleteCustomColumn,
    listSemanticMappings,
    addSemanticMapping,
    deleteSemanticMapping,
    listClassificationRules,
    addClassificationRule,
    deleteClassificationRule,
} from '@/server/traces'
import type {
    ClassificationRule,
    CustomColumnDef,
    SemanticMapping,
} from '@everstack/proto/everstack/traces/v1/traces_service_pb'

const {
    Button,
    Dialog,
    DialogContent,
    DialogDescription,
    DialogTitle,
    Input,
    Popover,
    PopoverContent,
    PopoverTrigger,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Switch,
    Tooltip,
    TooltipProvider,
} = ui

export const CUSTOM_COLUMNS_QUERY_KEY = ['trace-custom-columns'] as const
export const SEMANTIC_MAPPINGS_QUERY_KEY = ['trace-semantic-mappings'] as const
export const CLASSIFICATION_RULES_QUERY_KEY = ['trace-classification-rules'] as const

type Tab = 'columns' | 'mappings' | 'rules'

const EMPTY_COLUMNS: CustomColumnDef[] = []
const EMPTY_MAPPINGS: SemanticMapping[] = []
const EMPTY_RULES: ClassificationRule[] = []

const SOURCES = [
    { value: 'attribute_path', label: 'Span attribute', ref: 'Attribute key', hint: 'cloud.region' },
    { value: 'metadata_path', label: 'Metadata', ref: 'Metadata field', hint: 'customer_tier' },
    { value: 'score_name', label: 'Score', ref: 'Score name', hint: 'helpfulness' },
] as const

const VALUE_TYPES = [
    { value: 'string', label: 'Text' },
    { value: 'number', label: 'Number' },
    { value: 'bool', label: 'Yes / no' },
    { value: 'date', label: 'Date' },
] as const

// Typed fields an attribute can be aliased into. Keep in sync with the
// backend validFields set.
const FIELDS = [
    { value: 'model', label: 'Model' },
    { value: 'provider', label: 'Provider' },
    { value: 'session', label: 'Session' },
    { value: 'user', label: 'User' },
    { value: 'cost', label: 'Cost' },
    { value: 'input', label: 'Input' },
    { value: 'output', label: 'Output' },
    { value: 'input_tokens', label: 'Input tokens' },
    { value: 'output_tokens', label: 'Output tokens' },
    { value: 'total_tokens', label: 'Total tokens' },
] as const

const ATTR_KEY_PATTERN = /^[a-zA-Z0-9_.:/-]{1,128}$/
const SPAN_PATTERN = /^[a-zA-Z0-9_.:/%-]{1,128}$/
const KIND_PATTERN = /^[a-zA-Z0-9_ -]{1,40}$/

const typeLabel = (v: string) => VALUE_TYPES.find((t) => t.value === v)?.label ?? v
const fieldLabel = (v: string) => FIELDS.find((f) => f.value === v)?.label ?? v
const errorText = (e: unknown, fallback: string) => (e instanceof Error ? e.message : fallback)

const FIELD_LABEL = 'flex min-w-0 flex-col gap-1.5 text-xs text-brand-main-400'
const TAG =
    'shrink-0 rounded px-1.5 py-px text-[11.5px] text-brand-main-400 shadow-[0_0_0_0.5px_var(--es-edge-strong)]'

function useSetupData() {
    const columns = useQuery({ queryKey: CUSTOM_COLUMNS_QUERY_KEY, queryFn: () => listCustomColumns(), staleTime: 60_000 })
    const mappings = useQuery({ queryKey: SEMANTIC_MAPPINGS_QUERY_KEY, queryFn: () => listSemanticMappings(), staleTime: 60_000 })
    const rules = useQuery({ queryKey: CLASSIFICATION_RULES_QUERY_KEY, queryFn: () => listClassificationRules(), staleTime: 60_000 })
    return {
        columns: columns.data ?? EMPTY_COLUMNS,
        columnsLoaded: columns.isSuccess,
        mappings: mappings.data ?? EMPTY_MAPPINGS,
        rules: rules.data ?? EMPTY_RULES,
    }
}

/** The tab-row button and its menu. */
export function TraceSetupMenu() {
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    const { columns, mappings, rules } = useSetupData()
    const [menuOpen, setMenuOpen] = useState(false)
    const [tab, setTab] = useState<Tab | null>(null)
    const showOperational = search.showOperational === 'true'
    const total = columns.length + mappings.length + rules.length

    const openTab = (t: Tab) => {
        setMenuOpen(false)
        setTab(t)
    }

    const items: { tab: Tab; label: string; icon: ReactNode; count: number }[] = [
        { tab: 'columns', label: 'Custom columns', icon: <Columns3 className='size-3.5' />, count: columns.length },
        { tab: 'mappings', label: 'Attribute mappings', icon: <Shuffle className='size-3.5' />, count: mappings.length },
        { tab: 'rules', label: 'Trace kind rules', icon: <Tags className='size-3.5' />, count: rules.length },
    ]

    return (
        <>
            <Popover open={menuOpen} onOpenChange={setMenuOpen}>
                <TooltipProvider>
                    <Tooltip content='Trace setup'>
                        <PopoverTrigger asChild>
                            <button type='button' aria-label='Trace setup' className={cn('relative', QUIET_ICON_BUTTON)}>
                                <SlidersHorizontal className='size-3.5' />
                                {total > 0 && (
                                    <span className='absolute -top-0.5 -right-0.5 grid h-3.5 min-w-3.5 place-items-center rounded-full bg-[var(--es-press)] px-0.5 text-[9px] leading-none font-medium text-brand-main-200 shadow-[0_0_0_0.5px_var(--es-edge-strong)]'>
                                        {total}
                                    </span>
                                )}
                            </button>
                        </PopoverTrigger>
                    </Tooltip>
                </TooltipProvider>
                <PopoverContent align='end' sideOffset={6} className='w-[284px] p-1'>
                    {items.map((item) => (
                        <button
                            key={item.tab}
                            type='button'
                            onClick={() => openTab(item.tab)}
                            className='flex h-8 w-full items-center gap-2.5 rounded-md px-2 text-left text-[13.5px] text-brand-main-100 outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:bg-[var(--es-hover)]'
                        >
                            <span className='grid size-4 shrink-0 place-items-center text-brand-main-400'>{item.icon}</span>
                            <span className='flex-1 truncate'>{item.label}</span>
                            <span className='w-5 shrink-0 text-right text-xs text-brand-main-450 tabular-nums'>
                                {item.count || ''}
                            </span>
                        </button>
                    ))}
                    <div className='mx-2 my-1 h-px bg-[var(--es-edge)]' />
                    <label className='flex cursor-pointer items-start gap-2.5 rounded-md px-2 py-1.5 hover:bg-[var(--es-hover)]'>
                        <span className='grid size-4 h-5 shrink-0 place-items-center text-brand-main-400'>
                            <Eye className='size-3.5' />
                        </span>
                        <span className='min-w-0 flex-1'>
                            <span className='block text-[13.5px] leading-5 text-brand-main-100'>Show operational traces</span>
                            <span className='mt-0.5 block text-xs leading-4 text-brand-main-450'>
                                Health checks, warm-ups and other traces without a model call.
                            </span>
                        </span>
                        <Switch
                            className='mt-0.5'
                            checked={showOperational}
                            onCheckedChange={(on: boolean) =>
                                navigate({
                                    search: (prev) => ({ ...prev, showOperational: on ? 'true' : undefined }),
                                    replace: true,
                                })
                            }
                        />
                    </label>
                </PopoverContent>
            </Popover>
            <TraceSetupDialog tab={tab} onTabChange={setTab} />
        </>
    )
}

function TraceSetupDialog({ tab, onTabChange }: { tab: Tab | null; onTabChange: (tab: Tab | null) => void }) {
    const data = useSetupData()
    const tabsRef = useRef<HTMLDivElement>(null)
    const tabs: { id: Tab; label: string; count: number }[] = [
        { id: 'columns', label: 'Columns', count: data.columns.length },
        { id: 'mappings', label: 'Attribute mappings', count: data.mappings.length },
        { id: 'rules', label: 'Kind rules', count: data.rules.length },
    ]
    const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

    return (
        <Dialog open={tab !== null} onOpenChange={(open) => !open && onTabChange(null)}>
            <DialogContent showCloseButton={false} className='!gap-0 overflow-hidden !p-0 sm:max-w-[640px]'>
                <div className='flex items-start gap-3 px-5 pt-[18px]'>
                    <div className='min-w-0'>
                        <DialogTitle className='text-[15px] font-semibold'>Trace setup</DialogTitle>
                        <DialogDescription className='mt-1 text-[13px] leading-normal text-brand-main-300'>
                            How traces from your app are read and shown. Changes apply to every trace in this workspace.
                        </DialogDescription>
                    </div>
                    <button type='button' aria-label='Close' onClick={() => onTabChange(null)} className={cn('ml-auto', QUIET_ICON_BUTTON)}>
                        <X className='size-4' />
                    </button>
                </div>

                <div ref={tabsRef} role='tablist' className='relative mx-5 mt-3 flex w-fit gap-0.5 rounded-md bg-[var(--es-control-bg)] p-0.5 shadow-[inset_0_0_0_0.5px_var(--es-edge)]'>
                    {tabs.map((t) => (
                        <button
                            key={t.id}
                            type='button'
                            role='tab'
                            aria-selected={tab === t.id}
                            data-tab-on={tab === t.id || undefined}
                            onClick={() => onTabChange(t.id)}
                            className={cn(
                                'relative flex h-8 items-center gap-1.5 rounded-md px-2 text-[13.5px] outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                                tab === t.id ? 'font-medium text-brand-main-50' : 'text-brand-main-200 hover:bg-[var(--es-hover)] hover:text-brand-main-50',
                            )}
                        >
                            {t.label}
                            {t.count > 0 && <span className='text-brand-main-450 tabular-nums'>{t.count}</span>}
                        </button>
                    ))}
                    <SlidingMark rowRef={tabsRef} watch={tab} variant='pill' />
                </div>

                <div className='min-h-[236px] px-5 pt-4'>
                    {tab === 'columns' && <ColumnsTab columns={data.columns} loaded={data.columnsLoaded} />}
                    {tab === 'mappings' && <MappingsTab mappings={data.mappings} />}
                    {tab === 'rules' && <RulesTab rules={data.rules} />}
                </div>

                <div className='mt-[18px] flex items-center gap-2 border-t border-[var(--es-edge)] px-5 py-3 text-[12.5px] text-brand-main-450'>
                    {plural(data.columns.length, 'column', 'columns')} · {plural(data.mappings.length, 'mapping', 'mappings')} ·{' '}
                    {plural(data.rules.length, 'rule', 'rules')}
                    <span className='flex-1' />
                    <Button type='button' variant='outline' size='sm' onClick={() => onTabChange(null)}>
                        Done
                    </Button>
                </div>
            </DialogContent>
        </Dialog>
    )
}

/** A bordered list of definitions, or a dashed empty box. */
function DefinitionList({ empty, children }: { empty: ReactNode; children: ReactNode[] }) {
    if (children.length === 0) {
        return (
            <div className='flex min-h-11 items-center rounded-[10px] border border-dashed border-[var(--es-edge-strong)] px-4 py-3 text-[13px] leading-normal text-brand-main-300'>
                {empty}
            </div>
        )
    }
    return <ul className='max-h-56 overflow-auto rounded-[10px] shadow-[0_0_0_0.5px_var(--es-edge-strong)]'>{children}</ul>
}

function DefinitionRow({
    children,
    onRemove,
    disabled,
}: {
    children: ReactNode
    onRemove: () => void
    disabled?: boolean
}) {
    return (
        <li className='flex h-11 items-center gap-3 pr-2 pl-3 text-[13.5px] not-first:border-t not-first:border-[var(--es-edge)] hover:bg-[var(--es-hover)]'>
            {children}
            <button
                type='button'
                // Static label: session replay records attributes, and the
                // row's visible text already names what is removed.
                aria-label='Remove'
                disabled={disabled}
                onClick={onRemove}
                className={cn('ml-auto size-[26px] hover:text-danger', QUIET_ICON_BUTTON)}
            >
                <Trash2 className='size-3.5' />
            </button>
        </li>
    )
}

function Arrow() {
    return <ArrowRight className='size-3 shrink-0 text-brand-main-450' aria-hidden />
}

function Choice({
    value,
    onChange,
    options,
    label,
}: {
    value: string
    onChange: (v: string) => void
    options: readonly { value: string; label: string }[]
    label: string
}) {
    return (
        <Select value={value} onValueChange={onChange}>
            <SelectTrigger aria-label={label} className='h-8 w-full text-[13.5px]'>
                <SelectValue />
            </SelectTrigger>
            <SelectContent align='start'>
                {options.map((o) => (
                    <SelectItem key={o.value} value={o.value} className='text-[13px]'>
                        {o.label}
                    </SelectItem>
                ))}
            </SelectContent>
        </Select>
    )
}

function ColumnsTab({ columns, loaded }: { columns: CustomColumnDef[]; loaded: boolean }) {
    const queryClient = useQueryClient()
    const [label, setLabel] = useState('')
    const [source, setSource] = useState<string>('attribute_path')
    const [ref, setRef] = useState('')
    const [valueType, setValueType] = useState<string>('string')
    const meta = SOURCES.find((s) => s.value === source) ?? SOURCES[0]
    const invalidate = () => queryClient.invalidateQueries({ queryKey: CUSTOM_COLUMNS_QUERY_KEY })

    const upsert = useMutation({
        mutationFn: upsertCustomColumn,
        onSuccess: () => {
            invalidate()
            setLabel('')
            setRef('')
        },
        onError: (e: unknown) => toast.error(errorText(e, 'Failed to add column')),
    })
    const remove = useMutation({
        mutationFn: (key: string) => deleteCustomColumn(key),
        onSuccess: invalidate,
        onError: (e: unknown) => toast.error(errorText(e, 'Failed to remove column')),
    })

    const key = columnKey(label, columns) || columnKey(ref, columns) || columnKey(`column_${columns.length + 1}`, columns)
    // Until the list has loaded a new key cannot be told from an existing one.
    const canAdd = loaded && label.trim() !== '' && ref.trim() !== ''

    return (
        <>
            <DefinitionList empty='No custom columns yet. Add one to show a value from each trace as its own column.'>
                {columns.map((c) => (
                    <DefinitionRow key={c.key} onRemove={() => remove.mutate(c.key)} disabled={remove.isPending}>
                        <span className='truncate text-brand-main-50'>{c.label}</span>
                        <Arrow />
                        <span className='min-w-0 truncate font-mono text-xs text-brand-main-400'>
                            {c.source === 'score_name' ? 'score ' : c.source === 'metadata_path' ? 'metadata.' : ''}
                            {c.sourceRef}
                        </span>
                        <span className={TAG}>{typeLabel(c.valueType)}</span>
                    </DefinitionRow>
                ))}
            </DefinitionList>
            <form
                className='mt-3 grid grid-cols-[minmax(0,1fr)_132px_minmax(0,1.2fr)_108px_auto] items-end gap-2'
                onSubmit={(e) => {
                    e.preventDefault()
                    if (!canAdd) return
                    upsert.mutate({ key, label: label.trim(), valueType, source, sourceRef: ref.trim(), position: columns.length })
                }}
            >
                <label className={FIELD_LABEL}>
                    Label
                    <Input autoFocus value={label} onChange={(e) => setLabel(e.target.value)} placeholder='Region' className='h-8 text-[13.5px]' />
                </label>
                <div className={FIELD_LABEL}>
                    From
                    <Choice label='From' value={source} onChange={setSource} options={SOURCES} />
                </div>
                <label className={FIELD_LABEL}>
                    {meta.ref}
                    <Input value={ref} onChange={(e) => setRef(e.target.value)} placeholder={meta.hint} spellCheck={false} className='h-8 font-mono text-[12.5px]' />
                </label>
                <div className={FIELD_LABEL}>
                    Type
                    <Choice label='Type' value={valueType} onChange={setValueType} options={VALUE_TYPES} />
                </div>
                <Button type='submit' variant='outline' size='sm' className='h-8 gap-1.5' disabled={!canAdd || upsert.isPending}>
                    <Plus className='size-3.5' />
                    Add
                </Button>
            </form>
            <p className='mt-2 text-xs text-brand-main-450'>
                Shows as a column after the built-in ones. Traces without the value show a dash.
            </p>
        </>
    )
}

function MappingsTab({ mappings }: { mappings: SemanticMapping[] }) {
    const queryClient = useQueryClient()
    const [field, setField] = useState<string>('model')
    const [attrKey, setAttrKey] = useState('')
    const invalidate = () => queryClient.invalidateQueries({ queryKey: SEMANTIC_MAPPINGS_QUERY_KEY })
    const sorted = useMemo(() => [...mappings].sort((a, b) => a.field.localeCompare(b.field)), [mappings])

    const add = useMutation({
        mutationFn: () => addSemanticMapping(field, attrKey.trim()),
        onSuccess: () => {
            invalidate()
            setAttrKey('')
        },
        onError: (e: unknown) => toast.error(errorText(e, 'Failed to add mapping')),
    })
    const remove = useMutation({
        mutationFn: (m: { field: string; attrKey: string }) => deleteSemanticMapping(m.field, m.attrKey),
        onSuccess: invalidate,
        onError: (e: unknown) => toast.error(errorText(e, 'Failed to remove mapping')),
    })
    const valid = ATTR_KEY_PATTERN.test(attrKey.trim())

    return (
        <>
            <DefinitionList empty='No mappings. Add one when your SDK names attributes differently, so its model, user or token counts fill the built-in columns.'>
                {sorted.map((m) => (
                    <DefinitionRow
                        key={`${m.field}:${m.attrKey}`}
                       
                        onRemove={() => remove.mutate({ field: m.field, attrKey: m.attrKey })}
                        disabled={remove.isPending}
                    >
                        <span className='min-w-0 truncate font-mono text-xs text-brand-main-100'>{m.attrKey}</span>
                        <Arrow />
                        <span className='truncate text-brand-main-50'>{fieldLabel(m.field)}</span>
                    </DefinitionRow>
                ))}
            </DefinitionList>
            <form
                className='mt-3 grid grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_auto] items-end gap-2'
                onSubmit={(e) => {
                    e.preventDefault()
                    if (valid) add.mutate()
                }}
            >
                <label className={FIELD_LABEL}>
                    Attribute key
                    <Input autoFocus value={attrKey} onChange={(e) => setAttrKey(e.target.value)} placeholder='my_app.model_id' spellCheck={false} className='h-8 font-mono text-[12.5px]' />
                </label>
                <div className={FIELD_LABEL}>
                    Fills
                    <Choice label='Fills' value={field} onChange={setField} options={FIELDS} />
                </div>
                <Button type='submit' variant='outline' size='sm' className='h-8 gap-1.5' disabled={!valid || add.isPending}>
                    <Plus className='size-3.5' />
                    Add
                </Button>
            </form>
            <p className={cn('mt-2 text-xs', attrKey && !valid ? 'text-danger' : 'text-brand-main-450')}>
                {attrKey && !valid
                    ? 'Letters, digits and . _ : / - only.'
                    : 'Read when the standard attribute is missing. Applies to traces as they arrive.'}
            </p>
        </>
    )
}

function RulesTab({ rules }: { rules: ClassificationRule[] }) {
    const queryClient = useQueryClient()
    const [pattern, setPattern] = useState('')
    const [kind, setKind] = useState('')
    const invalidate = () => queryClient.invalidateQueries({ queryKey: CLASSIFICATION_RULES_QUERY_KEY })

    const add = useMutation({
        mutationFn: () => addClassificationRule(pattern.trim(), kind.trim()),
        onSuccess: () => {
            invalidate()
            setPattern('')
            setKind('')
        },
        onError: (e: unknown) => toast.error(errorText(e, 'Failed to add rule')),
    })
    const remove = useMutation({
        mutationFn: (r: { pattern: string; kind: string }) => deleteClassificationRule(r.pattern, r.kind),
        onSuccess: invalidate,
        onError: (e: unknown) => toast.error(errorText(e, 'Failed to remove rule')),
    })
    const patternOk = SPAN_PATTERN.test(pattern.trim())
    const kindOk = KIND_PATTERN.test(kind.trim())
    const bad = (pattern && !patternOk) || (kind && !kindOk)

    return (
        <>
            <DefinitionList empty='No rules. Agent, workflow and sandbox traces are recognised already; add a rule to tag your own, like retriever spans as retrieval.'>
                {rules.map((r) => (
                    <DefinitionRow
                        key={`${r.pattern}:${r.kind}`}
                       
                        onRemove={() => remove.mutate({ pattern: r.pattern, kind: r.kind })}
                        disabled={remove.isPending}
                    >
                        <span className='min-w-0 truncate font-mono text-xs text-brand-main-100'>{r.pattern}</span>
                        <Arrow />
                        <span className={cn(TAG, 'text-brand-main-200')}>{r.kind}</span>
                    </DefinitionRow>
                ))}
            </DefinitionList>
            <form
                className='mt-3 grid grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_auto] items-end gap-2'
                onSubmit={(e) => {
                    e.preventDefault()
                    if (patternOk && kindOk) add.mutate()
                }}
            >
                <label className={FIELD_LABEL}>
                    Span name
                    <Input autoFocus value={pattern} onChange={(e) => setPattern(e.target.value)} placeholder='retriever.%' spellCheck={false} className='h-8 font-mono text-[12.5px]' />
                </label>
                <label className={FIELD_LABEL}>
                    Kind
                    <Input value={kind} onChange={(e) => setKind(e.target.value)} placeholder='retrieval' className='h-8 text-[13.5px]' />
                </label>
                <Button type='submit' variant='outline' size='sm' className='h-8 gap-1.5' disabled={!patternOk || !kindOk || add.isPending}>
                    <Plus className='size-3.5' />
                    Add
                </Button>
            </form>
            <p className={cn('mt-2 text-xs', bad ? 'text-danger' : 'text-brand-main-450')}>
                {bad
                    ? 'Span names take letters, digits and . _ : / % -; kinds take letters, digits, spaces, _ and -.'
                    : <>Use <code className='font-mono text-[11.5px] text-brand-main-300'>%</code> as a wildcard. A matching span adds the kind to its trace.</>}
            </p>
        </>
    )
}

