/**
 * The schema-driven ESQL filter bar: a single text field where typing `@`
 * opens the field list (each field with a one-line description), picking a
 * field suggests its values, and a footer offers operator chips, quick
 * filters and the docs. EsqlFilterBar renders this when given a `dialect`;
 * surfaces without one keep the URL-bound chip bar.
 *
 * The page owns parsing and the committed query: `onApply` gets the text and
 * returns an error message, or null when it took it.
 */
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react'
import { ArrowUpRight, Search, X } from 'lucide-react'
import { cn } from '@/lib/utils'

/** A semantic colour for a value or quick filter, from the status tokens. */
export type EsqlTone = 'danger' | 'warning' | 'success' | 'info'

export type EsqlSchemaValue = { value: string; description?: string }

export type EsqlSchemaField = {
    /** Written after `@`. */
    name: string
    /** One line, shown next to the name in the list. */
    description: string
    /** What goes between the field and its value when picked. Default `:`. */
    op?: string
    /** Fixed values, offered first. */
    values?: EsqlSchemaValue[]
    /** More values, such as ones the page has loaded; may be async. */
    suggest?: (prefix: string) => string[] | Promise<string[]>
    /** Colour for a value with a natural meaning (stderr, a failed exit code). */
    tone?: (value: string) => EsqlTone | undefined
}

export type EsqlQuickFilter = { label: string; term: string; tone?: EsqlTone }

export type EsqlDialect = {
    /** The committed query. */
    value: string
    /** Takes the query; returns an error message, or null when applied. */
    onApply: (query: string) => string | null
    fields: EsqlSchemaField[]
    /** Offer the `-`, `AND` and `OR` chips (only for parsers that accept them). */
    operators?: boolean
    quickFilters?: EsqlQuickFilter[]
    /** Whether a quick filter's term is in the committed query. */
    isTermOn?: (term: string) => boolean
    onToggleTerm?: (term: string) => void
    docsHref?: string
    placeholder?: string
    /** Extra controls at the end of the row. */
    trailing?: ReactNode
}

export type CaretContext =
    | { mode: 'none' }
    | { mode: 'fields'; prefix: string; start: number; end: number }
    | { mode: 'values'; field: string; prefix: string; start: number; end: number }

const FIELD_TOKEN = /^@([\w.]*)$/
const VALUE_TOKEN = /^@([\w.]+)(!=|>=|<=|:|=|>|<)(.*)$/s

/**
 * What the caret is in: a field name after `@`, a field's value, or neither.
 * `start`/`end` bound the text a pick replaces (the `@name`, or the value).
 */
export function caretContext(text: string, caret: number, fieldNames: ReadonlySet<string>): CaretContext {
    let tokenStart = 0
    let quote: string | null = null
    for (let i = 0; i < caret; i++) {
        const ch = text[i]
        if (quote) {
            if (ch === quote) quote = null
        } else if (ch === '"' || ch === "'") {
            quote = ch
        } else if (/\s/.test(ch)) {
            tokenStart = i + 1
        }
    }
    let tokenEnd = caret
    while (tokenEnd < text.length && !/\s/.test(text[tokenEnd])) tokenEnd++
    let start = tokenStart
    if (text[start] === '-') start++
    const token = text.slice(start, caret)

    const f = FIELD_TOKEN.exec(token)
    if (f) return { mode: 'fields', prefix: f[1], start, end: tokenEnd }
    const v = VALUE_TOKEN.exec(token)
    if (v && fieldNames.has(v[1])) {
        const valueStart = start + 1 + v[1].length + v[2].length
        return { mode: 'values', field: v[1], prefix: v[3].replace(/^["']/, ''), start: valueStart, end: tokenEnd }
    }
    return { mode: 'none' }
}

const quoteIfNeeded = (v: string) => (/[\s"']/.test(v) ? `"${v.replace(/"/g, '\\"')}"` : v)

type Item =
    | { kind: 'field'; field: EsqlSchemaField }
    | { kind: 'value'; value: string; description?: string; tone?: EsqlTone }

const MAX_VALUES = 8

/*
 * Syntax colours, matching the ESQL editor's highlighter (esql-editor.tsx):
 * field keys and keywords are brand-secondary-300. That step is pale lilac
 * in the light theme, so light uses 600, the same pairing the terminal's
 * magenta uses. Values take the status tokens the log rows use.
 */
const KEY = 'text-brand-secondary-300 light:text-brand-secondary-600'
const KEY_SIGIL = 'text-brand-secondary-400 light:text-brand-secondary-500'
const TONE_TEXT: Record<EsqlTone, string> = {
    danger: 'text-danger',
    warning: 'text-warning',
    success: 'text-success',
    info: 'text-info',
}
/** Quick filters keep their tone through hover and press; the fill shows the state. */
const TONE_FILTER: Record<EsqlTone, string> = {
    danger: 'text-danger hover:text-danger',
    warning: 'text-warning hover:text-warning',
    success: 'text-success hover:text-success',
    info: 'text-info hover:text-info',
}

/**
 * `row` is a full-width band under a toolbar. `field` is a search box that
 * sits inside a toolbar row next to other controls; its menus open under
 * the box instead of the page gutter.
 */
export type DialectFilterBarVariant = 'row' | 'field'

export function DialectFilterBar({ dialect, className, variant = 'row' }: { dialect: EsqlDialect; className?: string; variant?: DialectFilterBarVariant }) {
    const field = variant === 'field'
    const { value, onApply, fields, operators, quickFilters = [], isTermOn, onToggleTerm, docsHref, placeholder, trailing } = dialect
    const [draft, setDraft] = useState(value)
    const [caret, setCaret] = useState(0)
    const [focused, setFocused] = useState(false)
    // Escape closes the menu until the text changes.
    const [dismissed, setDismissed] = useState(false)
    const [active, setActive] = useState(-1)
    const [error, setError] = useState<string | null>(null)
    const [asyncValues, setAsyncValues] = useState<{ key: string; values: string[] }>({ key: '', values: [] })
    const inputRef = useRef<HTMLInputElement>(null)
    const listId = useId()

    // A quick filter or a page reset changes the committed query: show it.
    useEffect(() => {
        setDraft(value)
        setError(null)
    }, [value])

    const names = useMemo(() => new Set(fields.map((f) => f.name)), [fields])
    const ctx = useMemo(() => caretContext(draft, caret, names), [draft, caret, names])
    // An empty field shows the list on focus, as a way in; nothing is
    // highlighted, so Enter still applies.
    const discovery = ctx.mode === 'none' && draft.trim() === ''
    const open = focused && !dismissed && (ctx.mode !== 'none' || discovery)

    const valueField = ctx.mode === 'values' ? fields.find((f) => f.name === ctx.field) : undefined
    const suggestKey = ctx.mode === 'values' ? `${ctx.field}\u0000${ctx.prefix}` : ''
    useEffect(() => {
        if (!open || !valueField?.suggest) return
        let live = true
        const prefix = ctx.mode === 'values' ? ctx.prefix : ''
        Promise.resolve(valueField.suggest(prefix))
            .then((values) => live && setAsyncValues({ key: suggestKey, values }))
            .catch(() => live && setAsyncValues({ key: suggestKey, values: [] }))
        return () => {
            live = false
        }
        // suggestKey covers the field and prefix.
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [open, suggestKey, valueField])

    const items: Item[] = useMemo(() => {
        if (!open) return []
        if (ctx.mode === 'values') {
            const p = ctx.prefix.toLowerCase()
            const seen = new Set<string>()
            const out: Item[] = []
            const add = (v: string, description?: string) => {
                if (seen.has(v) || (p && !v.toLowerCase().startsWith(p) && !v.toLowerCase().includes(p))) return
                seen.add(v)
                out.push({ kind: 'value', value: v, description, tone: valueField?.tone?.(v) })
            }
            for (const v of valueField?.values ?? []) add(v.value, v.description)
            if (asyncValues.key === suggestKey) for (const v of asyncValues.values) add(v)
            return out.slice(0, MAX_VALUES)
        }
        const p = ctx.mode === 'fields' ? ctx.prefix.toLowerCase() : ''
        const starts = fields.filter((f) => f.name.startsWith(p))
        const rest = p ? fields.filter((f) => !f.name.startsWith(p) && f.name.includes(p)) : []
        return [...starts, ...rest].map((field) => ({ kind: 'field', field }))
    }, [open, ctx, fields, valueField, asyncValues, suggestKey])

    // Typing `@` means "pick something": highlight the top row. The empty
    // field's list starts with nothing highlighted.
    const itemsKey = items.map((i) => (i.kind === 'field' ? i.field.name : i.value)).join('\u0000')
    useEffect(() => {
        setActive(discovery || items.length === 0 ? -1 : 0)
        // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [itemsKey, discovery])

    const syncCaret = () => setCaret(inputRef.current?.selectionStart ?? draft.length)

    /** Replace [start, end) with `text` and put the caret after it. */
    const splice = (start: number, end: number, text: string) => {
        const next = draft.slice(0, start) + text + draft.slice(end)
        const at = start + text.length
        setDraft(next)
        setCaret(at)
        setDismissed(false)
        setError(null)
        requestAnimationFrame(() => {
            inputRef.current?.focus()
            inputRef.current?.setSelectionRange(at, at)
        })
        return next
    }

    const apply = (query: string) => {
        const failure = onApply(query.trim())
        setError(failure)
        return failure === null
    }

    const pick = (item: Item) => {
        if (item.kind === 'field') {
            const op = item.field.op ?? ':'
            if (ctx.mode === 'fields') splice(ctx.start, ctx.end, `@${item.field.name}${op}`)
            else {
                // From the empty field's list: start a term at the caret.
                const before = draft.slice(0, caret)
                const lead = before && !/\s$/.test(before) ? ' ' : ''
                splice(caret, caret, `${lead}@${item.field.name}${op}`)
            }
            return
        }
        if (ctx.mode !== 'values') return
        const after = draft.slice(ctx.end)
        const next = splice(ctx.start, ctx.end, quoteIfNeeded(item.value) + (after.startsWith(' ') ? '' : ' '))
        apply(next)
        setDismissed(true)
    }

    const insertOperator = (op: '-' | 'AND' | 'OR') => {
        const at = inputRef.current?.selectionStart ?? draft.length
        if (op === '-') {
            // Negate the term the caret is in, or start a negated one.
            let start = at
            while (start > 0 && !/\s/.test(draft[start - 1])) start--
            if (draft[start] === '-') return
            splice(start, start, '-')
            return
        }
        const before = draft.slice(0, at)
        splice(at, at, `${before && !/\s$/.test(before) ? ' ' : ''}${op} `)
    }

    const showFooter = open && (operators || quickFilters.length > 0 || !!docsHref)
    const dirty = draft.trim() !== value.trim()
    const activeId = active >= 0 ? `${listId}-opt-${active}` : undefined

    return (
        <div className={cn('relative shrink-0', !field && 'border-b border-[var(--es-edge)]', className)}>
            <div
                className={cn(
                    'flex min-w-0 items-center gap-1.5 text-sm',
                    field
                        ? 'h-9 rounded-md bg-[var(--es-control-bg)] pr-1 pl-2.5 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)] transition-shadow focus-within:shadow-[inset_0_0_0_1px_var(--es-focus)]'
                        : 'min-h-11 flex-wrap px-4 py-1',
                )}
                onClick={() => inputRef.current?.focus()}
            >
                <Search aria-hidden className="mr-1 size-3.5 shrink-0 text-brand-main-450" />
                <input
                    ref={inputRef}
                    role="combobox"
                    aria-label="Filter"
                    aria-expanded={open}
                    aria-controls={listId}
                    aria-autocomplete="list"
                    aria-activedescendant={activeId}
                    aria-invalid={error ? true : undefined}
                    value={draft}
                    spellCheck={false}
                    autoComplete="off"
                    placeholder={placeholder ?? 'Filter: type @ for fields, or any text'}
                    onChange={(e) => {
                        setDraft(e.target.value)
                        setCaret(e.target.selectionStart ?? e.target.value.length)
                        setDismissed(false)
                        if (error) setError(null)
                    }}
                    onSelect={syncCaret}
                    onFocus={() => {
                        setFocused(true)
                        syncCaret()
                    }}
                    onBlur={() => {
                        setFocused(false)
                        setDismissed(false)
                    }}
                    onKeyDown={(e) => {
                        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
                            if (!open) {
                                if (e.key === 'ArrowDown') setDismissed(false)
                                return
                            }
                            if (items.length === 0) return
                            e.preventDefault()
                            const step = e.key === 'ArrowDown' ? 1 : -1
                            setActive((a) => (a < 0 ? (step > 0 ? 0 : items.length - 1) : (a + step + items.length) % items.length))
                            return
                        }
                        if (e.key === 'Tab' && open && items.length > 0 && !e.shiftKey) {
                            e.preventDefault()
                            pick(items[active >= 0 ? active : 0])
                            return
                        }
                        if (e.key === 'Enter') {
                            e.preventDefault()
                            if (open && active >= 0 && items[active]) pick(items[active])
                            else {
                                apply(draft)
                                // Close the menu either way, so an error shows.
                                setDismissed(true)
                            }
                            return
                        }
                        if (e.key === 'Escape') {
                            e.preventDefault()
                            if (open) setDismissed(true)
                            else if (dirty) {
                                setDraft(value)
                                setError(null)
                            } else inputRef.current?.blur()
                        }
                    }}
                    className={cn(
                        'min-w-0 flex-1 bg-transparent px-1 font-mono text-[13px] text-brand-main-50 outline-none placeholder:font-sans placeholder:text-brand-main-450',
                        field ? 'h-full placeholder:text-brand-main-400' : 'h-9 min-w-[140px]',
                    )}
                />
                {dirty && !error && (
                    <span className="hidden shrink-0 text-xs text-brand-main-450 sm:inline">
                        <kbd className="rounded bg-[var(--es-control-bg)] px-1 py-px font-sans text-[10.5px] text-brand-main-400 shadow-[0_0_0_0.5px_var(--es-edge)]">↵</kbd> to apply
                    </span>
                )}
                {draft && (
                    <button
                        type="button"
                        aria-label="Clear filter"
                        className="grid size-6 shrink-0 place-items-center rounded-md text-brand-main-450 outline-none hover:bg-[var(--es-hover)] hover:text-brand-main-100 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                        onMouseDown={(e) => e.preventDefault()}
                        onClick={(e) => {
                            e.stopPropagation()
                            setDraft('')
                            setCaret(0)
                            apply('')
                            inputRef.current?.focus()
                        }}
                    >
                        <X className="size-3.5" />
                    </button>
                )}
                {trailing}
            </div>

            {open && (
                <div
                    className={cn(
                        'absolute top-full z-30 mt-1.5 overflow-hidden rounded-lg bg-[var(--es-raised-bg)] shadow-[var(--es-shadow-floating)]',
                        field ? 'left-0 w-[min(560px,calc(100vw-2rem))]' : 'left-4 w-[min(560px,calc(100%-2rem))]',
                    )}
                    onMouseDown={(e) => e.preventDefault()}
                >
                    <div className="px-2.5 pt-2 pb-1 text-[11.5px] font-medium text-brand-main-450">
                        {ctx.mode === 'values' ? `Values for @${ctx.field}` : 'Fields'}
                    </div>
                    <ul id={listId} role="listbox" aria-label={ctx.mode === 'values' ? 'Values' : 'Fields'} className="max-h-[280px] overflow-auto px-1 pb-1 scrollbar-macos">
                        {items.map((item, i) => {
                            const label = item.kind === 'field' ? `@${item.field.name}` : item.value
                            const description = item.kind === 'field' ? item.field.description : item.description
                            return (
                                <li
                                    key={label}
                                    id={`${listId}-opt-${i}`}
                                    role="option"
                                    aria-selected={i === active}
                                    onMouseEnter={() => setActive(i)}
                                    onClick={() => pick(item)}
                                    className={cn(
                                        'flex min-h-8 cursor-default items-center gap-3 rounded-md px-2.5 py-1 transition-colors',
                                        i === active && 'bg-[var(--es-hover)]',
                                    )}
                                >
                                    <span
                                        className={cn(
                                            'w-28 shrink-0 truncate font-mono text-[12.5px] max-sm:w-24',
                                            item.kind === 'field' ? KEY : (item.tone && TONE_TEXT[item.tone]) || 'text-brand-main-50',
                                        )}
                                    >
                                        {item.kind === 'field' ? (
                                            <>
                                                <span className={KEY_SIGIL}>@</span>
                                                {item.field.name}
                                            </>
                                        ) : (
                                            label
                                        )}
                                    </span>
                                    {description && <span className="min-w-0 truncate text-[12.5px] text-brand-main-400">{description}</span>}
                                </li>
                            )
                        })}
                        {items.length === 0 && (
                            <li role="presentation" className="px-2.5 py-1.5 text-[12.5px] text-brand-main-400">
                                {ctx.mode === 'values' ? 'Type a value, then press Enter' : 'No field by that name'}
                            </li>
                        )}
                    </ul>
                    {showFooter && (
                        <div className="flex flex-wrap items-center gap-1.5 border-t border-[var(--es-edge)] px-2.5 py-2">
                            {operators && (
                                <>
                                    {(['-', 'AND', 'OR'] as const).map((op) => (
                                        <button
                                            key={op}
                                            type="button"
                                            onClick={() => insertOperator(op)}
                                            className="h-6 min-w-6 rounded-md bg-[var(--es-control-bg)] px-1.5 font-mono text-[11.5px] text-brand-secondary-300 shadow-[inset_0_0_0_0.5px_var(--es-edge)] outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-secondary-200 light:text-brand-secondary-600 light:hover:text-brand-secondary-700"
                                        >
                                            {op}
                                        </button>
                                    ))}
                                    {quickFilters.length > 0 && <span aria-hidden className="mx-1 h-4 w-px bg-[var(--es-edge-strong)]" />}
                                </>
                            )}
                            {quickFilters.map((q) => {
                                const on = isTermOn?.(q.term) ?? false
                                return (
                                    <button
                                        key={q.term}
                                        type="button"
                                        aria-pressed={on}
                                        onClick={() => onToggleTerm?.(q.term)}
                                        className={cn(
                                            'h-6 rounded-md px-2 text-[12px] whitespace-nowrap outline-none transition-colors',
                                            on
                                                ? 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
                                                : 'text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50',
                                            q.tone && TONE_FILTER[q.tone],
                                        )}
                                    >
                                        {q.label}
                                    </button>
                                )
                            })}
                            {docsHref && (
                                <a
                                    href={docsHref}
                                    target="_blank"
                                    rel="noreferrer"
                                    className="ml-auto inline-flex h-6 items-center gap-1 rounded-md px-1.5 text-[12px] text-brand-main-300 outline-none hover:bg-[var(--es-hover)] hover:text-brand-main-50"
                                >
                                    Documentation
                                    <ArrowUpRight aria-hidden className="size-3" />
                                </a>
                            )}
                        </div>
                    )}
                </div>
            )}

            {error && !open && (
                <div role="alert" className={cn('absolute top-full z-20 mt-1 rounded border border-danger-border bg-danger-surface px-2.5 py-1.5 text-[12px] text-danger shadow-xl', field ? 'left-0' : 'left-4')}>
                    {error}
                </div>
            )}
        </div>
    )
}
