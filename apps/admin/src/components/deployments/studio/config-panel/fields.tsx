import { replayBlock } from '@/lib/replay-privacy'
import { useId, useMemo, useRef, useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Input, Switch } from '@everstack/ui/components'
import { Braces, Check, ChevronDown, Plus, Trash2, X } from 'lucide-react'
import type { JsonObject } from '@everstack/client'
import { QUIET_BUTTON, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { useStudioStore } from '@/stores/studio-store'
import { useExecutionStore } from '@/stores/execution-store'
import { cn } from '@/lib/utils'
import { mappingPreview, referenceData } from '../utils/references'
import { isObject, parseObject, validKey } from '../testing/cases'
import type { JsonValue } from '../types'

export const control = 'w-full min-w-0 rounded-md border border-[var(--es-edge-strong)] bg-brand-main-900 px-2.5 py-1.5 text-[13px] text-brand-main-100 placeholder:text-brand-main-400 focus:outline-none focus:ring-2 focus:ring-[var(--es-focus)] disabled:opacity-50'
export const hint = 'text-xs leading-relaxed text-brand-main-400'
export const caption = 'text-xs font-medium text-brand-main-200'
export const small = cn(QUIET_BUTTON, 'h-6 px-1.5 text-xs')
const { Popover, PopoverContent, PopoverTrigger } = ui

export function Choice({ label, value, onChange, children, disabled }: {
    label: string; value: string; onChange: (v: string) => void; children: ReactNode; disabled?: boolean
}) {
    const id = useId()
    return <div className="min-w-0 space-y-1.5">
        <label className={'block ' + caption} htmlFor={id}>{label}</label>
        <div className="relative">
            <select id={id} {...replayBlock} className={cn(control, 'appearance-none truncate pr-7')} value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>
                {children}
            </select>
            <ChevronDown aria-hidden className="pointer-events-none absolute right-2 top-1/2 size-3.5 -translate-y-1/2 text-brand-main-400" />
        </div>
    </div>
}

export function Toggle({ label, checked, onChange, disabled }: {
    label: string; checked: boolean; onChange: (v: boolean) => void; disabled?: boolean
}) {
    return <label className="flex items-center justify-between gap-3 text-[13px] text-brand-main-100">
        {label}<Switch disabled={disabled} checked={checked} onCheckedChange={onChange} />
    </label>
}

export function NumberField({ label, value, min, max, step = 1, onChange }: {
    label: string; value: number; min: number; max: number; step?: number; onChange: (v: number) => void
}) {
    return <label className="block space-y-1.5">
        <span className={caption}>{label}</span>
        <Input type="number" className="h-8 text-[13px]" value={value} min={min} max={max} step={step}
            onChange={(e) => onChange(Number(e.target.value))} />
    </label>
}

function useReferenceData(item?: boolean) {
    const nodeId = useStudioStore((s) => s.selectedNodeId)
    const nodes = useStudioStore((s) => s.nodes)
    const edges = useStudioStore((s) => s.edges)
    const variables = useStudioStore((s) => s.sessionVariables)
    const events = useExecutionStore((s) => s.events)
    const samples = useExecutionStore((s) => s.mappingSamples)
    const test = useExecutionStore((s) => s.runningCase ? s.suite.find((c) => c.id === s.runningCase) : s.suite[s.selectedCase])
    const chat = useExecutionStore((s) => s.chatSample)
    const pins = useExecutionStore((s) => s.pinnedOutputs)
    const metadata = useExecutionStore((s) => s.metadata)
    return useMemo(() => referenceData({
        nodeId: nodeId ?? '', nodes, edges, input: chat ?? test?.input ?? '', variables,
        caseOverrides: chat === null ? test?.variables : undefined,
        events: events.length ? events : samples, pins, metadata, item,
    }), [nodeId, nodes, edges, chat, test, variables, events, samples, pins, metadata, item])
}

function MappingSample({ item, text, path, json }: { item?: boolean; text: string; path?: boolean; json?: boolean }) {
    const data = useReferenceData(item)
    const sample = mappingPreview(text, data, path, json)
    if (!sample) return null
    return <output className={cn(hint, 'block break-words [overflow-wrap:anywhere]')} aria-label="Mapping preview">
        {sample.hint || <><span>{item ? 'First item' : 'Sample'} · {sample.type}</span>
            <code className="mt-0.5 block whitespace-pre-wrap text-xs text-brand-main-200">{sample.value}</code></>}
    </output>
}

function AvailableData({ item, choose }: { item?: boolean; choose: (path: string) => void }) {
    const [search, setSearch] = useState('')
    const { paths } = useReferenceData(item)
    const filtered = paths.filter((ref) => (ref.path + ' ' + ref.group).toLowerCase().includes(search.toLowerCase()))
    return <>
        <div className="p-2 es-rule-b">
            <Input type="search" autoFocus aria-label="Search data" placeholder="Find a field or step" value={search} onChange={(e) => setSearch(e.target.value)} className="h-8 text-[13px]" />
        </div>
        <div className="max-h-64 overflow-y-auto p-1">
            {filtered.map(({ path, group, type, preview }) => <button type="button" key={path} onClick={() => choose(path)}
                className="flex w-full flex-col items-start gap-0.5 rounded px-2 py-1.5 text-left hover:bg-[var(--es-press)] focus-visible:bg-[var(--es-press)]">
                <span className="w-full truncate text-xs text-brand-main-400">{group}{type && ' · ' + type}</span>
                <code className="break-all text-xs text-brand-main-50">{path}</code>
                {preview !== undefined && <span className="block w-full truncate text-xs text-brand-main-300">{preview}</span>}
            </button>)}
            {!filtered.length && <p className={cn(hint, 'p-2')}>No matching fields. Run a test to discover the output shape.</p>}
        </div>
        <p className={cn(hint, 'border-t border-[var(--es-edge)] px-3 py-2')}>Use dots for nested fields and [0] for the first item.</p>
    </>
}

export function MappedText({ label, value, onChange, path, item, rows = 1, placeholder, plain, json }: {
    label: string; value: string; onChange: (v: string) => void; path?: boolean; item?: boolean
    rows?: number; placeholder?: string; plain?: boolean; json?: boolean
}) {
    const [open, setOpen] = useState(false)
    const [focused, setFocused] = useState(false)
    const editorId = useId()
    const editor = useRef<HTMLTextAreaElement>(null)
    function insert(reference: string) {
        const field = editor.current
        if (!field) return
        const { selectionStart: start, selectionEnd: end } = field
        let text = '{{' + reference + '}}'
        // Insert a quoted JSON string when the cursor isn't inside one.
        if (json && (value.slice(0, start).replace(/\\./g, '').match(/"/g)?.length ?? 0) % 2 === 0) text = JSON.stringify(text)
        onChange(path ? reference : value.slice(0, start) + text + value.slice(end))
        setOpen(false)
        requestAnimationFrame(() => {
            field.focus()
            const at = path ? reference.length : start + text.length
            field.setSelectionRange(at, at)
        })
    }
    return <div className="min-w-0 space-y-1">
        <div className="flex items-center justify-between gap-1">
            <label htmlFor={editorId} className={caption}>{label}</label>
            {!plain && <Popover open={open} onOpenChange={setOpen}>
                <PopoverTrigger asChild>
                    <button type="button" className={small}><Braces aria-hidden />Map<span className="sr-only"> {label}</span></button>
                </PopoverTrigger>
                <PopoverContent className="w-[min(21rem,90vw)] p-0" align="end" onCloseAutoFocus={(e) => e.preventDefault()}>
                    <AvailableData item={item} choose={insert} />
                </PopoverContent>
            </Popover>}
        </div>
        <textarea ref={editor} value={value} onFocus={() => setFocused(true)} onBlur={() => setFocused(false)} onChange={(e) => onChange(e.target.value)}
            id={editorId} spellCheck={false} rows={rows} placeholder={placeholder}
            className={cn(control, 'block resize-y font-mono text-xs leading-5', rows === 1 && 'min-h-8')} />
        {!plain && focused && (path ? value.trim() : value.includes('{{')) &&
            <MappingSample item={item} text={value} path={path} json={json} />}
    </div>
}

type ValueKind = 'Text' | 'Number' | 'Boolean' | 'JSON' | 'Null'
function kindOf(value: JsonValue): ValueKind {
    if (value === null) return 'Null'
    if (typeof value === 'boolean') return 'Boolean'
    if (typeof value === 'number') return 'Number'
    if (typeof value === 'string') return 'Text'
    return 'JSON'
}

export function TypedValue({ label, value, onChange, item, plain, onValid }: {
    label: string; value: JsonValue; onChange: (v: JsonValue) => void; item?: boolean; plain?: boolean; onValid?: (valid: boolean) => void
}) {
    const [draft, setDraft] = useState<{ text: string; base: JsonValue }>()
    const [error, setError] = useState('')
    const kind = kindOf(value)
    function update(text: string) {
        try {
            const parsed = JSON.parse(text)
            if (kind === 'Number' ? typeof parsed !== 'number' || !Number.isFinite(parsed) : !isObject(parsed) && !Array.isArray(parsed)) throw new Error()
            setDraft({ text, base: parsed })
            onChange(parsed)
            setError('')
            onValid?.(true)
        } catch {
            setDraft({ text, base: value })
            setError(kind === 'Number' ? 'Enter a number' : 'Enter a JSON object or array')
            onValid?.(false)
        }
    }
    return <div className="space-y-1.5">
        <div className="flex items-center justify-between">
            <span className={caption}>{label}</span>
            <select {...replayBlock} aria-label={label + ' type'} className="rounded bg-brand-main-900 px-1 py-1 text-xs text-brand-main-200" value={kind} onChange={(e) => {
                const defaults = { Text: '', Number: 0, Boolean: true, JSON: {}, Null: null }
                setDraft(undefined)
                setError('')
                onValid?.(true)
                onChange(defaults[e.target.value as ValueKind])
            }}>
                {['Text', 'Number', 'Boolean', 'JSON', 'Null'].map((v) => <option key={v}>{v}</option>)}
            </select>
        </div>
        {kind === 'Boolean' ? <Toggle label={String(value)} checked={value === true} onChange={onChange} />
        : kind === 'Null' ? <code className={hint}>null</code>
        : kind === 'Text' ? <MappedText label={plain ? 'Text' : 'Text or expression'} plain={plain} item={item} value={String(value)} onChange={onChange} placeholder={plain ? 'Enter text' : '{{$input}}'} />
        : <MappedText label={kind} plain={plain || kind === 'Number'} json={kind === 'JSON'} item={item}
            rows={kind === 'JSON' ? 4 : 1} value={draft && draft.base === value ? draft.text : JSON.stringify(value, null, 2)} onChange={update} />}
        {error && <p role="alert" className="text-xs text-danger">{error}. The last valid value is still in use.</p>}
    </div>
}

export function Fields({ label, value, onChange, item, variables, plain, suggestions = [] }: {
    label: string; value: JsonObject; onChange: (fields: JsonObject) => void; item?: boolean; variables?: boolean; plain?: boolean
    suggestions?: { name: string; type: string; choices?: string[] }[]
}) {
    const [editing, setEditing] = useState<string | null>(null)
    const [name, setName] = useState('')
    const [draft, setDraft] = useState<JsonValue>('')
    const [raw, setRaw] = useState<string | null>(null)
    const [valid, setValid] = useState(true)
    const [error, setError] = useState('')
    const suggested = suggestions.find((s) => s.name === name)
    function edit(key: string, next: JsonValue = '') {
        setValid(true)
        setError('')
        setRaw(null)
        setEditing(key)
        setName(key)
        setDraft(next)
    }
    function apply() {
        try {
            const next = raw !== null ? parseObject(raw) : { ...value }
            if (raw === null) {
                if (!name.trim() || name !== name.trim()) throw new Error('Enter a field name without outer spaces')
                if (editing !== name && Object.hasOwn(next, name)) throw new Error('This name is already used')
                if (editing) delete next[editing]
                if (name === '__proto__') throw new Error('Choose a different field name')
                next[name] = draft
            }
            if (variables && !Object.keys(next).every(validKey)) throw new Error('Use up to 64 letters, numbers, _ or -, starting with a letter')
            onChange(next)
            setEditing(null)
            setRaw(null)
            setError('')
        } catch (e) {
            setError(e instanceof Error ? e.message : 'Invalid JSON')
        }
    }
    return <div className="min-w-0 space-y-2">
        <div className="flex items-center justify-between gap-2">
            <span className={caption}>{label}</span>
            {editing === null && raw === null && <div className="flex items-center gap-0.5">
                <button type="button" className={small} onClick={() => { setRaw(JSON.stringify(value, null, 2)); setError(''); setValid(true) }}><span className="sr-only">Edit {label} as </span>JSON</button>
                <button type="button" className={small} onClick={() => edit('')}><Plus aria-hidden />Add<span className="sr-only"> to {label}</span></button>
            </div>}
        </div>
        {raw === null && editing === null ? <>
            {!!Object.keys(value).length && <div className="divide-y divide-[var(--es-edge)] rounded-md border border-[var(--es-edge)]">
                {Object.entries(value).map(([key, field]) => <div key={key} className="flex min-w-0 items-center gap-1 pr-1">
                    <button className="min-w-0 flex-1 rounded px-2.5 py-2 text-left hover:bg-[var(--es-press)]" type="button" onClick={() => edit(key, field)}>
                        <span className="flex min-w-0 items-center justify-between gap-2">
                            <code className="truncate text-xs text-brand-main-100">{key}</code>
                            <span className="text-[11px] text-brand-main-400">{kindOf(field)}</span>
                        </span>
                        <span className="mt-0.5 block truncate font-mono text-xs text-brand-main-300">{JSON.stringify(field)}</span>
                    </button>
                    <QuietIconButton {...replayBlock} label={'Remove ' + key} icon={<Trash2 className="size-3.5" />} onClick={() => {
                        const next = { ...value }
                        delete next[key]
                        onChange(next)
                    }} />
                </div>)}
            </div>}
            {!Object.keys(value).length && !suggestions.length && <p className={hint}>No fields yet.</p>}
            {!!suggestions.length && <div className="flex max-h-36 flex-wrap gap-1 overflow-y-auto">
                {suggestions.filter((s) => !Object.hasOwn(value, s.name)).map((s) => <button type="button" key={s.name}
                    onClick={() => {
                        const initial = s.choices?.[0] ?? (s.type.endsWith('[]') ? [] : s.type === 'bool' || s.type === 'boolean' ? true : /^(?:u?int32|number|double|float)$/.test(s.type) ? 0 : '')
                        edit('', initial)
                        setName(s.name)
                    }} className={cn(small, 'min-w-0 border border-[var(--es-edge)]')}>
                    <span className="truncate">{s.name}</span><span className="text-brand-main-400">{s.type}</span>
                </button>)}
            </div>}
        </> : <div className="space-y-2.5 rounded-md border border-[var(--es-edge-strong)] p-2.5">
            {raw !== null ? <MappedText label="JSON object" json plain={plain} rows={7} item={item} value={raw} onChange={setRaw} /> : <>
                <Input autoFocus aria-label="Field name" value={name} onChange={(e) => setName(e.target.value)} placeholder="Field name" className="h-8 text-[13px]" />
                <TypedValue label="Value" value={draft} onChange={setDraft} item={item} plain={plain} onValid={setValid} />
                {!!suggested?.choices?.length && <div className="flex flex-wrap gap-1">{suggested.choices.map((choice) => <button className={small} type="button" key={choice} onClick={() => { setValid(true); setDraft(choice) }}>{choice}</button>)}</div>}
            </>}
            {error && <p role="alert" className="break-words text-xs text-danger">{error}</p>}
            <div className="flex items-center justify-end gap-1">
                <button type="button" className={small} onClick={() => { setEditing(null); setRaw(null) }}><X aria-hidden />Cancel</button>
                <button type="button" disabled={!valid} className={cn(small, 'bg-[var(--es-press)]')} onClick={apply}><Check aria-hidden />Apply</button>
            </div>
        </div>}
    </div>
}
