import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { Code2, Search, X } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { cn } from '@/lib/utils'
import { LOG_FIELDS, LOG_PRESETS, logQuerySource, parseLogEsql } from '@/utils/esql/logs'
import { EsqlEditor } from './esql-editor'
import { DialectFilterBar, type DialectFilterBarVariant, type EsqlDialect } from './esql-autocomplete'
import { useEsqlQueriesStore } from '@/stores/esql-queries-store'
import type { PickedModel } from '@/utils/model-picker'
import { filterCompletion, getFilterModel } from '@/server/filter-assistant'
import { isPlainWords, MAX_REQUEST_CHARS, writeFilter, type AiFilterContext } from '@/utils/esql/ai-filter'
import {
    clearedEsqlParams,
    describeEsql,
    esqlFromLegacyParams,
    ESQL_FIELDS,
    esqlToSearchParams,
    parseEsql,
    PRESETS,
    serializeEsql,
    type EsqlField,
    type EsqlNode,
    type EsqlQuery,
    type PresetId,
} from '@/utils/esql'

/**
 * ESQL filter bar (Surface 1 — compact). Committed filters render as neutral
 * chips (the literal ESQL token); the trailing input takes freeform ESQL with a
 * grouped Lens/facet autocomplete menu. Everything drives the tested esql engine
 * (parseEsql -> compileToListTracesParams). Chips and text are the same query.
 */

// Section heading inside the suggestions menu: sentence case, quiet.
const MENU_LABEL = 'pb-1 text-[11.5px] font-medium text-brand-main-450'

// Shorter names for the quick filters at the end of the row.
const QUICK_LABELS: Partial<Record<PresetId, string>> = { tool_error: 'Tool errors' }

// Facet families for the autocomplete menu, agent-shaped.
const FAMILIES: { label: string; fieldIds: string[] }[] = [
    { label: 'Outcome', fieldIds: ['status', 'output'] },
    { label: 'AI', fieldIds: ['model', 'provider', 'cache.hit'] },
    { label: 'Tooling', fieldIds: ['tool.name', 'tool.error'] },
    { label: 'Runtime', fieldIds: ['has', 'agent'] },
    { label: 'Cost & Latency', fieldIds: ['cost', 'duration', 'ttft', 'tokens.total'] },
    { label: 'Context', fieldIds: ['trace', 'user', 'session', 'thread', 'environment', 'correlation', 'tag'] },
]

const LOG_FAMILIES = [{ label: 'Log fields', fieldIds: LOG_FIELDS.map(field => field.id) }]

/** One chip per committed AST node. Label is the canonical ESQL token. */
type Chip = { token: string; index: number }

function chipToken(node: EsqlNode): string {
    if (node.kind === 'preset') return PRESETS[node.id]?.label ?? node.id
    return serializeEsql({ nodes: [node] })
}

/** Nearest field id/alias for a typo, for the did-you-mean hint. */
function didYouMean(name: string, fields: EsqlField[]): string | null {
    const n = name.toLowerCase()
    let best: string | null = null
    let bestScore = 0
    for (const field of fields) {
        for (const candidate of [field.id, ...(field.aliases ?? [])]) {
            const c = candidate.toLowerCase()
            let score = 0
            if (c.startsWith(n.slice(0, 3))) score = 3
            else if (c.includes(n.slice(0, 2))) score = 1
            if (Math.abs(c.length - n.length) <= 2 && c[0] === n[0]) score += 2
            if (score > bestScore) {
                bestScore = score
                best = field.id
            }
        }
    }
    return bestScore >= 3 ? best : null
}

type Suggestion =
    | { kind: 'preset'; id: PresetId; label: string }
    | { kind: 'field'; field: EsqlField; group: string }

/** A menu row: a suggestion, or one of the AI-written-filter rows around them. */
type MenuItem = Suggestion | { kind: 'ai' } | { kind: 'text-search' }

/** AI-written filter flow: plain words -> model -> parsed preview -> apply. */
type AiState =
    | { phase: 'idle' }
    | { phase: 'writing'; text: string }
    | { phase: 'preview'; text: string; esql: string; query: EsqlQuery }
    | { phase: 'failed'; text: string; message: string }

const AI_MODEL_KEY = ['filter-assistant-model'] as const
const PROVIDERS_HREF = '/vault/llm-providers'

// Neutral control surfaces from the console, shared by the AI preview.
const CONTROL = 'bg-[var(--es-control-bg)] shadow-[inset_0_0_0_0.5px_var(--es-edge)]'
const PRESSED = 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
const KBD = 'rounded bg-[var(--es-control-bg)] px-1 py-px font-sans text-[10.5px] text-brand-main-450 shadow-[0_0_0_0.5px_var(--es-edge)]'

const PROVIDER_NAMES: Record<string, string> = { anthropic: 'Anthropic', openai: 'OpenAI', google: 'Google', gemini: 'Google', vertex_ai: 'Vertex AI', bedrock: 'Bedrock', azure: 'Azure', mistral: 'Mistral', groq: 'Groq', xai: 'xAI' }

/** Who pays for an AI-written filter: the org's own provider key. Said every time. */
function usageNote(picked: PickedModel | null | undefined): string {
    if (!picked) return "Runs on your connected model provider and uses your tokens"
    const provider = PROVIDER_NAMES[picked.provider.toLowerCase()] ?? picked.provider
    return `Runs ${picked.model} on your ${provider} key and uses your tokens`
}

function currentFragment(draft: string): string {
    const m = draft.match(/(\S*)$/)
    return m ? m[1] : ''
}

/**
 * The committed query and the one way to change it. The bar, quick filters and
 * any summary that toggles a filter all go through this, so the URL is
 * always rebuilt the same way. `apply` returns an error message, or null.
 */
export function useEsqlQuery(search: Record<string, any>, navigate: (options: any) => void, resource: 'logs' | 'traces' = 'traces') {
    const pushHistory = useEsqlQueriesStore((s) => s.pushHistory)
    const source = resource === 'logs' ? logQuerySource(search) : search.q?.trim() || esqlFromLegacyParams(search)
    const parsed = useMemo(() => resource === 'logs' ? parseLogEsql(source) : parseEsql(source), [resource, source])
    const committed = parsed.ok ? parsed.query : { nodes: [] }

    const apply = (esql: string): string | null => {
        const value = esql.trim()
        if (resource === 'logs') {
            const parsed = parseLogEsql(value)
            if (!parsed.ok) return parsed.errors.join(' · ')
            navigate({ search: { ...search, query: undefined, status: undefined, q: value || undefined }, replace: true })
            return null
        }
        const result = esqlToSearchParams(value)
        if (!result.ok) return result.error ?? 'Invalid filter'
        navigate({
            search: {
                ...search,
                ...clearedEsqlParams(),
                ...result.params,
                q: value || undefined,
                // Applying a search pauses live tailing so results stay put while
                // you read them; clearing leaves the live state untouched.
                ...(value ? { live: 'false' } : { span: undefined }),
            },
            replace: true,
        })
        if (value)
            pushHistory(value, {
                range: typeof search.range === 'string' ? search.range : undefined,
                from: typeof search.from === 'string' ? search.from : undefined,
                to: typeof search.to === 'string' ? search.to : undefined,
            })
        return null
    }

    const hasPreset = (id: PresetId) => committed.nodes.some((n) => n.kind === 'preset' && n.id === id)

    /** Add the preset, or take it out if it is already on. */
    const togglePreset = (id: PresetId) =>
        apply(
            serializeEsql({
                nodes: hasPreset(id)
                    ? committed.nodes.filter((n) => !(n.kind === 'preset' && n.id === id))
                    : [...committed.nodes, { kind: 'preset', id } as EsqlNode],
            }),
        )

    return { committed, parsed, source, apply, hasPreset, togglePreset }
}

type UrlFilterBarProps = {
    dialect?: undefined
    search: Record<string, any>
    navigate: (options: any) => void
    placeholder?: string
    className?: string
    /** boxed: a bordered field. row: the full-width filter line under the tabs. */
    variant?: 'boxed' | 'row'
    resource?: 'logs' | 'traces'
    /** Presets offered as one-click toggles at the end of the row. */
    quickFilters?: PresetId[]
    /**
     * Offer "Write a filter for …" when the draft is plain words. `context`
     * returns the model/provider ids the model may map words onto; it is read
     * at generate time only.
     */
    aiFilters?: { context?: () => AiFilterContext }
}

/**
 * The shared ESQL filter bar. By default it is bound to the page's URL
 * (Traces, Logs): committed filters show as chips and the query lives in
 * `?q=`. Passing a `dialect` opts into the schema-driven bar instead: one text
 * field with the `@` field list, value suggestions, operator chips, quick
 * filters and a docs link, with the page owning the query and its parser.
 */
export function EsqlFilterBar(props: UrlFilterBarProps | { dialect: EsqlDialect; className?: string; variant?: DialectFilterBarVariant }) {
    if (props.dialect) return <DialectFilterBar dialect={props.dialect} className={props.className} variant={(props as { variant?: DialectFilterBarVariant }).variant} />
    return <UrlEsqlFilterBar {...(props as UrlFilterBarProps)} />
}

function UrlEsqlFilterBar({
    search,
    navigate,
    placeholder,
    className,
    variant = 'boxed',
    resource = 'traces',
    quickFilters = [],
    aiFilters,
}: UrlFilterBarProps) {
    const row = variant === 'row'
    const logs = resource === 'logs'
    const emptyHint = placeholder ?? (row
        ? `Filter ${resource}: status:error, duration>2s, model:gpt-4o, or any text`
        : 'Filter or search…')
    const catalog = logs ? LOG_FIELDS : ESQL_FIELDS
    const families = logs ? LOG_FAMILIES : FAMILIES
    const [draft, setDraft] = useState('')
    const [open, setOpen] = useState(false)
    const [editorOpen, setEditorOpen] = useState(false)
    // -1 = nothing highlighted; the user must arrow into the list to select.
    const [active, setActive] = useState(-1)
    const [error, setError] = useState<string | null>(null)
    const [suggestion, setSuggestion] = useState<string | null>(null)
    const inputRef = useRef<HTMLInputElement>(null)
    // The bar and its menu: a pointerdown outside it dismisses the AI panel.
    const rootRef = useRef<HTMLDivElement>(null)
    // Set while Escape is backing out, so the blur handler doesn't re-commit.
    const escapingRef = useRef(false)
    // Committed query comes from the canonical `?q=` ESQL string when present
    // (so span-scoped Tier-2 chips survive), else derived from legacy flat params.
    const { committed, source, apply: applyQuery, hasPreset, togglePreset } = useEsqlQuery(search, navigate, resource)

    const chips: Chip[] = useMemo(
        () => committed.nodes.map((node, index) => ({ token: chipToken(node), index })),
        [committed],
    )

    // Quick filters only render in the row layout.
    const quickKey = row ? quickFilters.join(',') : ''
    const onToolbar = useMemo(() => new Set(quickKey ? (quickKey.split(',') as PresetId[]) : []), [quickKey])

    const suggestions: Suggestion[] = useMemo(() => {
        if (!open) return []
        const frag = currentFragment(draft).toLowerCase()
        const presets: Suggestion[] = (logs ? LOG_PRESETS : Object.keys(PRESETS) as PresetId[])
            // Lenses already on the toolbar as quick filters aren't offered twice.
            .filter((id) => !onToolbar.has(id))
            .filter((id) => !frag || id.startsWith(frag) || PRESETS[id].label.toLowerCase().includes(frag))
            .map((id) => ({ kind: 'preset', id, label: PRESETS[id].label }))
        const fields: Suggestion[] = families.flatMap((fam) =>
            fam.fieldIds
                .map((fid) => catalog.find((f) => f.id === fid))
                .filter((f): f is EsqlField => Boolean(f))
                .filter((f) => {
                    if (!frag) return true
                    return f.id.toLowerCase().startsWith(frag) || f.label.toLowerCase().includes(frag) || (f.aliases ?? []).some((a) => a.toLowerCase().startsWith(frag))
                })
                .map((f) => ({ kind: 'field' as const, field: f, group: fam.label })),
        )
        return [...presets, ...fields]
    }, [open, draft, onToolbar, logs, catalog, families])

    // ── AI-written filters ────────────────────────────────────────────────
    const queryClient = useQueryClient()
    const [ai, setAi] = useState<AiState>({ phase: 'idle' })
    // Read by the blur timeout, which closes over a stale render.
    const aiRef = useRef(ai)
    aiRef.current = ai
    const abortRef = useRef<AbortController | null>(null)
    const runRef = useRef(0)
    const plainWords = !!aiFilters && isPlainWords(draft)
    // Fetched lazily (first time plain words show up) and cached; never per keystroke.
    const modelQuery = useQuery({
        queryKey: AI_MODEL_KEY,
        queryFn: getFilterModel,
        enabled: plainWords && open,
        staleTime: 5 * 60_000,
        retry: false,
    })
    // Only a successful, empty model list means "no provider". A failed lookup
    // keeps the row; generating then falls back to text search.
    const noProvider = modelQuery.isSuccess && modelQuery.data === null
    const showAiRow = plainWords && open && ai.phase === 'idle'

    // While the AI panel is up, only the panel is visible, so nothing in the
    // suggestion list is navigable.
    const items: MenuItem[] = useMemo(() => {
        if (ai.phase !== 'idle') return []
        if (!showAiRow) return suggestions
        return [...(noProvider ? [] : [{ kind: 'ai' } as const]), ...suggestions, { kind: 'text-search' }]
    }, [ai.phase, showAiRow, noProvider, suggestions])
    // The model sees at most MAX_REQUEST_CHARS; the row and preview say so.
    const aiText = draft.trim().slice(0, MAX_REQUEST_CHARS)
    const aiTruncated = draft.trim().length > MAX_REQUEST_CHARS
    const suggestionOffset = items[0]?.kind === 'ai' ? 1 : 0

    const cancelAi = () => {
        runRef.current += 1
        abortRef.current?.abort()
        abortRef.current = null
        setAi({ phase: 'idle' })
    }

    // Abort an in-flight completion when the bar unmounts.
    useEffect(() => () => abortRef.current?.abort(), [])

    const generate = async () => {
        const text = aiText
        if (!aiFilters || !isPlainWords(text) || noProvider) return
        abortRef.current?.abort()
        const controller = new AbortController()
        abortRef.current = controller
        const run = ++runRef.current
        const stale = () => run !== runRef.current || controller.signal.aborted
        setAi({ phase: 'writing', text })
        setOpen(true)
        setActive(-1)
        try {
            const picked =
                modelQuery.data !== undefined
                    ? modelQuery.data
                    : await queryClient.fetchQuery({ queryKey: AI_MODEL_KEY, queryFn: getFilterModel, staleTime: 5 * 60_000 })
            if (stale()) return
            if (!picked) {
                setAi({ phase: 'failed', text, message: 'Writing filters needs a connected model provider.' })
                return
            }
            const result = await writeFilter({
                text,
                complete: filterCompletion(picked.model),
                context: aiFilters.context?.(),
                signal: controller.signal,
            })
            if (stale()) return
            setAi(
                result.ok
                    ? { phase: 'preview', text, esql: result.esql, query: result.query }
                    : { phase: 'failed', text, message: 'Couldn’t write a filter for that' },
            )
        } catch {
            if (stale()) return
            setAi({ phase: 'failed', text, message: 'Couldn’t reach the model' })
        } finally {
            if (abortRef.current === controller) abortRef.current = null
        }
    }

    // While the AI panel is up, Escape works even after focus left the bar.
    const aiBusy = ai.phase !== 'idle'
    useEffect(() => {
        if (!aiBusy) return
        const onKey = (e: KeyboardEvent) => {
            if (e.key !== 'Escape' || document.activeElement === inputRef.current) return
            e.preventDefault()
            cancelAi()
        }
        window.addEventListener('keydown', onKey)
        return () => window.removeEventListener('keydown', onKey)
    }, [aiBusy])

    // A pointerdown outside the bar and its menu dismisses the AI panel (and
    // cancels a write in flight). It never commits the draft.
    useEffect(() => {
        if (!aiBusy) return
        const onPointerDown = (e: PointerEvent) => {
            if (rootRef.current?.contains(e.target as Node)) return
            // This pointerdown is about to blur the input; like Escape, mark that
            // blur as handled so it doesn't commit the plain words as text.
            if (document.activeElement === inputRef.current) escapingRef.current = true
            cancelAi()
            setOpen(false)
        }
        document.addEventListener('pointerdown', onPointerDown)
        return () => document.removeEventListener('pointerdown', onPointerDown)
    }, [aiBusy])

    // Reset highlight to "none" as the draft/menu changes — no preselection.
    useEffect(() => setActive(-1), [draft, open])

    // Global shortcuts: "/" focuses the search; Cmd/Ctrl+"/" opens the editor.
    useEffect(() => {
        const onKey = (e: KeyboardEvent) => {
            const el = e.target as HTMLElement | null
            const typing =
                !!el &&
                (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.isContentEditable)
            if (e.key === '/' && (e.metaKey || e.ctrlKey)) {
                e.preventDefault()
                setOpen(false)
                setEditorOpen(true)
                return
            }
            if (e.key === '/' && !e.altKey && !typing) {
                e.preventDefault()
                inputRef.current?.focus()
                setOpen(true)
            }
        }
        window.addEventListener('keydown', onKey)
        return () => window.removeEventListener('keydown', onKey)
    }, [])

    /** Rebuild the full ESQL string, compile, and replace the managed params. */
    const apply = (esql: string) => {
        const failure = applyQuery(esql)
        if (failure) {
            setError(failure)
            const m = failure.match(/Unknown field: (\S+)/)
            setSuggestion(m ? didYouMean(m[1], catalog) : null)
            return false
        }
        setError(null)
        setSuggestion(null)
        return true
    }

    const commitDraft = () => {
        // Any commit ends an AI attempt (e.g. Enter on the failed panel).
        setAi({ phase: 'idle' })
        const merged = [serializeEsql(committed), draft].filter((s) => s.trim()).join(' ')
        if (apply(merged)) setDraft('')
    }

    /** Commit the previewed filter in place of the plain-words draft. */
    const applyAi = () => {
        if (ai.phase !== 'preview') return
        const merged = [serializeEsql(committed), ai.esql].filter((x) => x.trim()).join(' ')
        setAi({ phase: 'idle' })
        if (apply(merged)) {
            setDraft('')
            setOpen(false)
        }
        inputRef.current?.focus()
    }

    /** Put the previewed filter in the draft for tweaking. */
    const editAi = () => {
        if (ai.phase !== 'preview') return
        setDraft(`${ai.esql} `)
        setAi({ phase: 'idle' })
        setOpen(true)
        requestAnimationFrame(() => inputRef.current?.focus())
    }

    /** The plain-words fallback: run the draft exactly as Enter does today. */
    const searchText = () => {
        setAi({ phase: 'idle' })
        commitDraft()
        setOpen(false)
    }

    const chooseItem = (item: MenuItem) => {
        if (item.kind === 'ai') void generate()
        else if (item.kind === 'text-search') searchText()
        else chooseSuggestion(item)
    }

    const removeChip = (index: number) => {
        apply(serializeEsql({ nodes: committed.nodes.filter((_, i) => i !== index) }))
        inputRef.current?.focus()
    }

    const editChip = (index: number) => {
        const token = serializeEsql({ nodes: [committed.nodes[index]] })
        apply(serializeEsql({ nodes: committed.nodes.filter((_, i) => i !== index) }))
        setDraft((prev) => `${prev ? `${prev} ` : ''}${token} `)
        setOpen(true)
        requestAnimationFrame(() => inputRef.current?.focus())
    }

    const clearAll = () => {
        cancelAi()
        apply('')
        setDraft('')
        inputRef.current?.focus()
    }

    const chooseSuggestion = (s: Suggestion) => {
        if (s.kind === 'preset') {
            const merged = [serializeEsql(committed), s.id].filter((x) => x.trim()).join(' ')
            if (apply(merged)) setDraft('')
        } else {
            const token = `${s.field.id}${logs && (s.field.type === 'number' || s.field.type === 'duration') ? '>' : ':'}`
            setDraft((prev) => prev.replace(/(\S*)$/, token))
            setOpen(true)
        }
        requestAnimationFrame(() => inputRef.current?.focus())
    }

    const hasContent = chips.length > 0 || draft.length > 0

    return (
        <div ref={rootRef} className={cn('relative', row && 'shrink-0 border-b border-[var(--es-edge)]', className)}>
            <div
                className={cn(
                    row
                        ? 'flex h-11 min-w-0 items-center gap-1.5 overflow-hidden px-4 text-sm max-md:h-auto max-md:min-h-11 max-md:flex-wrap max-md:py-1'
                        : 'flex min-h-8 min-w-0 flex-wrap items-center gap-1 rounded border bg-brand-main-950 px-1 py-0.5 text-sm transition-colors focus-within:border-brand-secondary-500/70 focus-within:shadow-[0_0_0_3px_rgba(118,126,255,0.13)] light:bg-white/90',
                    !row && (error ? 'border-danger-border' : 'border-brand-main-500'),
                )}
                onClick={() => inputRef.current?.focus()}
            >
                <Search
                    className={cn(
                        'shrink-0',
                        row ? 'mr-1 size-3.5 text-brand-main-450' : 'ml-0.5 size-4 text-white/35 light:text-black/35',
                    )}
                />

                {chips.map((chip) => (
                    <span
                        key={`${chip.token}-${chip.index}`}
                        className={cn(
                            'inline-flex shrink-0 items-center font-mono text-[12px]',
                            row
                                ? 'h-6 gap-1 rounded-md bg-[var(--es-control-bg)] pr-1 pl-2 text-brand-main-100 shadow-[0_0_0_0.5px_var(--es-edge-strong)]'
                                : 'gap-1.5 rounded border border-brand-main-500 bg-brand-main-700/60 py-0.5 pl-2 pr-1 text-white/90 light:bg-black/5 light:text-black/80',
                        )}
                    >
                        <button
                            type="button"
                            className="outline-none"
                            onMouseDown={(e) => e.preventDefault()}
                            onClick={(e) => {
                                e.stopPropagation()
                                editChip(chip.index)
                            }}
                            title="Edit filter"
                        >
                            {chip.token}
                        </button>
                        <button
                            type="button"
                            aria-label="Remove filter"
                            className={cn(
                                row
                                    ? 'grid size-4 place-items-center rounded-sm text-brand-main-450 hover:bg-[var(--es-hover)] hover:text-brand-main-100'
                                    : 'text-white/35 hover:text-white/80 light:text-black/35 light:hover:text-black/70',
                            )}
                            onMouseDown={(e) => e.preventDefault()}
                            onClick={(e) => {
                                e.stopPropagation()
                                removeChip(chip.index)
                            }}
                        >
                            <X className="size-3" />
                        </button>
                    </span>
                ))}

                <input
                    ref={inputRef}
                    aria-label={logs ? 'Search logs' : undefined}
                    value={draft}
                    onChange={(e) => {
                        if (ai.phase !== 'idle') cancelAi()
                        setDraft(e.target.value)
                        setOpen(true)
                        if (error) setError(null)
                    }}
                    onFocus={() => setOpen(true)}
                    onKeyDown={(e) => {
                        if (ai.phase === 'writing') {
                            // Typing cancels via onChange; Enter/Tab do nothing mid-write.
                            if (e.key === 'Escape') {
                                e.preventDefault()
                                cancelAi()
                            } else if (e.key === 'Enter' || e.key === 'Tab') {
                                e.preventDefault()
                            }
                            return
                        }
                        if (ai.phase === 'preview') {
                            if (e.key === 'Enter') {
                                e.preventDefault()
                                applyAi()
                                return
                            }
                            if (e.key === 'Tab') {
                                e.preventDefault()
                                editAi()
                                return
                            }
                            if (e.key === 'Escape') {
                                e.preventDefault()
                                cancelAi()
                                return
                            }
                        }
                        if (ai.phase === 'failed') {
                            if (e.key === 'Escape') {
                                e.preventDefault()
                                cancelAi()
                                return
                            }
                            // Suggestions are hidden behind the panel: don't move or pick them.
                            if (e.key === 'ArrowDown' || e.key === 'ArrowUp' || e.key === 'Tab') {
                                e.preventDefault()
                                return
                            }
                        }
                        if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && plainWords && !noProvider) {
                            e.preventDefault()
                            void generate()
                            return
                        }
                        if (open && items.length > 0) {
                            if (e.key === 'ArrowDown') {
                                e.preventDefault()
                                // From -1 (none) step into the list; stop at the end.
                                setActive((a) => Math.min(a + 1, items.length - 1))
                                return
                            }
                            if (e.key === 'ArrowUp') {
                                e.preventDefault()
                                // Step back up; -1 returns to plain typing (no highlight).
                                setActive((a) => Math.max(a - 1, -1))
                                return
                            }
                            if (e.key === 'Tab' && suggestions.length > 0 && ai.phase === 'idle') {
                                // Tab completes the highlighted suggestion, or the top
                                // match; it never lands on the generate row.
                                e.preventDefault()
                                const highlighted = items[active]
                                const pick =
                                    highlighted && highlighted.kind !== 'ai' && highlighted.kind !== 'text-search'
                                        ? highlighted
                                        : suggestions[0]
                                chooseSuggestion(pick)
                                return
                            }
                        }
                        if (e.key === 'Enter') {
                            e.preventDefault()
                            // Only take a suggestion when one is highlighted; otherwise
                            // Enter runs exactly what was typed.
                            if (open && active >= 0 && items[active]) {
                                chooseItem(items[active])
                            } else {
                                commitDraft()
                                setOpen(false)
                            }
                            return
                        }
                        if (e.key === 'Escape') {
                            e.preventDefault()
                            setError(null)
                            escapingRef.current = true
                            // Escape backs all the way out: discard in-progress
                            // typing, else clear the active search, then close the
                            // menu and blur so the bar is idle (and "/" reopens it).
                            if (draft) {
                                setDraft('')
                            } else if (chips.length > 0) {
                                apply('')
                                setDraft('')
                            }
                            setOpen(false)
                            inputRef.current?.blur()
                            return
                        }
                        if (e.key === 'Backspace' && !draft && chips.length > 0) {
                            e.preventDefault()
                            removeChip(chips[chips.length - 1].index)
                        }
                    }}
                    onBlur={() => {
                        window.setTimeout(() => {
                            // Writing or previewing: keep the menu, never commit the
                            // plain words as text behind the user's back.
                            const phase = aiRef.current.phase
                            if (phase === 'writing' || phase === 'preview') return
                            if (phase === 'failed') setAi({ phase: 'idle' })
                            setOpen(false)
                            // Escape already handled this blur — don't re-commit.
                            if (escapingRef.current) {
                                escapingRef.current = false
                                return
                            }
                            if (draft.trim()) commitDraft()
                        }, 140)
                    }}
                    placeholder={chips.length === 0 ? emptyHint : row ? 'Add a filter…' : ''}
                    spellCheck={false}
                    className={cn(
                        'min-w-[110px] flex-1 bg-transparent px-1 font-mono text-[13px] outline-none placeholder:font-sans',
                        row
                            ? 'h-full text-brand-main-50 placeholder:text-brand-main-450'
                            : 'pt-0.5 text-white/90 placeholder:text-white/35 light:text-black/90 light:placeholder:text-black/35',
                    )}
                />

                {row ? (
                    <>
                        {hasContent && (
                            <button
                                type="button"
                                aria-label="Clear all filters"
                                className="grid size-6 shrink-0 place-items-center rounded-md text-brand-main-450 outline-none hover:bg-[var(--es-hover)] hover:text-brand-main-100 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                                onMouseDown={(e) => e.preventDefault()}
                                onClick={(e) => {
                                    e.stopPropagation()
                                    clearAll()
                                }}
                            >
                                <X className="size-3.5" />
                            </button>
                        )}
                        {quickFilters.length > 0 && (
                            // On a phone the quick filters take the row's second line.
                            <span className="ml-1 flex shrink-0 items-center gap-0.5 max-md:order-last max-md:ml-0 max-md:w-full max-md:overflow-x-auto max-md:scrollbar-hide">
                                {quickFilters.map((id) => {
                                    const on = hasPreset(id)
                                    return (
                                        <button
                                            key={id}
                                            type="button"
                                            aria-pressed={on}
                                            onMouseDown={(e) => e.preventDefault()}
                                            onClick={(e) => {
                                                e.stopPropagation()
                                                const failure = togglePreset(id)
                                                setError(failure)
                                            }}
                                            className={cn(
                                                'h-7 rounded-md px-2 text-[13px] whitespace-nowrap outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                                                on
                                                    ? 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
                                                    : 'text-brand-main-400 hover:bg-[var(--es-hover)] hover:text-brand-main-100',
                                            )}
                                        >
                                            {QUICK_LABELS[id] ?? PRESETS[id].label}
                                        </button>
                                    )
                                })}
                            </span>
                        )}
                        <span aria-hidden className="mx-1.5 h-4 w-px shrink-0 bg-[var(--es-edge-strong)]" />
                        <button
                            type="button"
                            aria-pressed={editorOpen}
                            title="Write a query (⌘/)"
                            onMouseDown={(e) => e.preventDefault()}
                            onClick={(e) => {
                                e.stopPropagation()
                                setOpen(false)
                                setEditorOpen((v) => !v)
                            }}
                            className={cn(
                                'inline-flex h-7 shrink-0 items-center gap-1.5 rounded-md pr-1 pl-2 text-[13px] outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
                                editorOpen
                                    ? 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
                                    : 'text-brand-main-300 hover:bg-[var(--es-hover)] hover:text-brand-main-50',
                            )}
                        >
                            <Code2 className="size-3.5" />
                            Query
                            <kbd className="rounded bg-[var(--es-control-bg)] px-1 py-px font-sans text-[10.5px] text-brand-main-450 shadow-[0_0_0_0.5px_var(--es-edge)]">
                                ⌘/
                            </kbd>
                        </button>
                    </>
                ) : (
                    <>
                        {!hasContent && !open && (
                            <kbd className="pointer-events-none mr-0.5 hidden rounded border border-brand-main-600 bg-brand-main-800/60 px-1.5 py-0.5 font-mono text-[10px] text-white/35 sm:inline light:border-black/10 light:bg-black/5 light:text-black/35">
                                /
                            </kbd>
                        )}
                        {hasContent && (
                            <Button
                                variant="ghost"
                                aria-label="Clear all filters"
                                className="text-white/35 hover:text-white/75"
                                onMouseDown={(e) => e.preventDefault()}
                                onClick={clearAll}
                            >
                                <X className="size-3.5" />
                            </Button>
                        )}
                        <Button
                            variant={editorOpen ? 'secondary' : 'outline'}
                            aria-label="Open ESQL editor"
                            title="ESQL editor (⌘/)"
                            onMouseDown={(e) => e.preventDefault()}
                            onClick={() => {
                                setOpen(false)
                                setEditorOpen((v) => !v)
                            }}
                        >
                            <Code2 className="size-3.5" />
                            Editor
                        </Button>
                    </>
                )}
            </div>

            {/* Editor pane: freeform ESQL. */}
            {editorOpen && (
                <EsqlEditor
                    variant={row ? 'rich' : 'compact'}
                    className={row ? 'right-4 left-4 w-auto' : undefined}
                    resource={resource}
                    initialValue={logs ? source : serializeEsql(committed)}
                    onApply={apply}
                    onClose={() => {
                        setEditorOpen(false)
                        inputRef.current?.focus()
                    }}
                />
            )}

            {/* Autocomplete menu: Lenses + grouped facet families, on the console's floating surface. */}
            {!editorOpen && open && (ai.phase !== 'idle' || showAiRow || suggestions.length > 0) && (
                <div
                    className={cn(
                        'absolute top-full z-30 mt-1.5 max-h-[380px] overflow-auto rounded-lg bg-[var(--es-raised-bg)] p-1 shadow-[var(--es-shadow-floating)] scrollbar-macos',
                        row ? 'left-4 w-[min(520px,calc(100%-2rem))]' : 'left-0 w-full',
                    )}
                >
                    {ai.phase !== 'idle' ? (
                        <AiPanel
                            state={ai}
                            onCancel={cancelAi}
                            onApply={applyAi}
                            onEdit={editAi}
                            onRetry={() => void generate()}
                            onSearchText={searchText}
                            picked={modelQuery.data}
                        />
                    ) : (
                    <>
                    {showAiRow &&
                        (noProvider ? (
                            <div className="flex h-8 items-center gap-2.5 rounded-md px-2.5 text-[13px]">
                                <span aria-hidden className="text-[12px] text-brand-main-500">
                                    ✦
                                </span>
                                <span className="truncate text-brand-main-400">
                                    Writing filters needs a connected model provider.
                                </span>
                                <Link
                                    to={PROVIDERS_HREF}
                                    className="ml-auto shrink-0 rounded-md px-1.5 py-0.5 text-[12.5px] text-brand-main-100 outline-none hover:bg-[var(--es-hover)]"
                                    onMouseDown={(e) => e.preventDefault()}
                                >
                                    Add provider
                                </Link>
                            </div>
                        ) : (
                            // No onMouseEnter highlight here: a resting pointer plus
                            // Enter must not call the model. CSS hover only.
                            <button
                                type="button"
                                className={cn(
                                    'flex h-8 w-full items-center gap-2.5 rounded-md px-2.5 text-left outline-none transition-colors hover:bg-[var(--es-hover)]',
                                    active === 0 && 'bg-[var(--es-hover)]',
                                )}
                                onMouseDown={(e) => e.preventDefault()}
                                onClick={() => void generate()}
                            >
                                <span aria-hidden className="text-[12px] text-brand-main-450">
                                    ✦
                                </span>
                                <span className="truncate text-[13px] text-brand-main-100">
                                    Write a filter for “{aiText}”
                                </span>
                                {aiTruncated && (
                                    <span className="shrink-0 text-[12px] text-brand-main-450">(first {MAX_REQUEST_CHARS} characters)</span>
                                )}
                                <kbd className={cn(KBD, 'ml-auto shrink-0')}>⌘↵</kbd>
                            </button>
                        ))}
                    {showAiRow && !noProvider && (
                        <p data-slot="ai-usage-note" className="truncate px-2.5 pb-1 pl-[30px] text-[11.5px] text-brand-main-450">
                            {usageNote(modelQuery.data)}
                        </p>
                    )}
                    {suggestions.some((s) => s.kind === 'preset') && (
                        <div className={cn('px-2.5 pt-1.5 pb-2', showAiRow && 'mt-1 border-t border-[var(--es-edge)]')}>
                            <div className={MENU_LABEL}>Lenses</div>
                            <div className="flex flex-wrap gap-1">
                                {suggestions.map((s, i) =>
                                    s.kind === 'preset' ? (
                                        <button
                                            key={s.id}
                                            type="button"
                                            className={cn(
                                                'h-7 rounded-md px-2.5 text-[13px] whitespace-nowrap outline-none transition-colors',
                                                i + suggestionOffset === active
                                                    ? 'bg-[var(--es-press)] text-brand-main-50 shadow-[inset_0_0_0_0.5px_var(--es-edge-strong)]'
                                                    : 'bg-[var(--es-control-bg)] text-brand-main-200 shadow-[inset_0_0_0_0.5px_var(--es-edge)]',
                                            )}
                                            onMouseDown={(e) => e.preventDefault()}
                                            onMouseEnter={() => setActive(i + suggestionOffset)}
                                            onClick={() => chooseSuggestion(s)}
                                        >
                                            {s.label}
                                        </button>
                                    ) : null,
                                )}
                            </div>
                        </div>
                    )}
                    {families.map((fam, f) => {
                        const rows = suggestions
                            .map((s, i) => ({ s, i }))
                            .filter(({ s }) => s.kind === 'field' && s.group === fam.label)
                        if (rows.length === 0) return null
                        return (
                            <div key={fam.label} className={cn('pb-1', (f > 0 || showAiRow || suggestions.some((s) => s.kind === 'preset')) && 'border-t border-[var(--es-edge)] pt-1')}>
                                <div className={cn(MENU_LABEL, 'px-2.5 pt-1.5')}>{fam.label}</div>
                                {rows.map(({ s, i }) =>
                                    s.kind === 'field' ? (
                                        <button
                                            key={s.field.id}
                                            type="button"
                                            className={cn(
                                                'flex h-8 w-full items-center gap-3 rounded-md px-2.5 text-left outline-none transition-colors',
                                                i + suggestionOffset === active && 'bg-[var(--es-hover)]',
                                            )}
                                            onMouseDown={(e) => e.preventDefault()}
                                            onMouseEnter={() => setActive(i + suggestionOffset)}
                                            onClick={() => chooseSuggestion(s)}
                                        >
                                            <span className="truncate text-[13px] text-brand-main-100">{s.field.label}</span>
                                            <span className="ml-auto shrink-0 font-mono text-[11.5px] text-brand-main-450">
                                                {s.field.id}
                                                {s.field.ops.includes('exists') ? ' exists' : s.field.type === 'number' || s.field.type === 'duration' ? ' >' : ':'}
                                            </span>
                                        </button>
                                    ) : null,
                                )}
                            </div>
                        )
                    })}
                    {showAiRow && (
                        <div className="mt-1 border-t border-[var(--es-edge)] pt-1">
                            <button
                                type="button"
                                className={cn(
                                    'flex h-8 w-full items-center gap-2.5 rounded-md px-2.5 text-left outline-none transition-colors',
                                    active === items.length - 1 && 'bg-[var(--es-hover)]',
                                )}
                                onMouseDown={(e) => e.preventDefault()}
                                onMouseEnter={() => setActive(items.length - 1)}
                                onClick={searchText}
                            >
                                <Search aria-hidden className="size-3.5 shrink-0 text-brand-main-450" />
                                <span className="truncate text-[13px] text-brand-main-100">Search all text instead</span>
                                <kbd className={cn(KBD, 'ml-auto shrink-0')}>↵</kbd>
                            </button>
                        </div>
                    )}
                    </>
                    )}
                </div>
            )}

            {error && (
                <div className={cn('absolute top-full z-20 mt-1 rounded border border-danger-border bg-danger-surface px-2.5 py-1.5 text-[12px] text-danger shadow-xl', row ? 'left-4' : 'left-0')}>
                    {error}
                    {suggestion && (
                        <Button
                            variant="link"
                            className="ml-2 h-auto p-0 text-danger underline decoration-dotted underline-offset-2 hover:text-white"
                            onMouseDown={(e) => e.preventDefault()}
                            onClick={() => {
                                setDraft((prev) => prev.replace(/(\S+)(\s*)$/, `${suggestion}:$2`))
                                setError(null)
                                setSuggestion(null)
                                inputRef.current?.focus()
                            }}
                        >
                            use {suggestion}
                        </Button>
                    )}
                </div>
            )}
        </div>
    )
}

/** The menu body while a filter is being written, previewed, or has failed. */
function AiPanel({
    state,
    onCancel,
    onApply,
    onEdit,
    onRetry,
    onSearchText,
    picked,
}: {
    picked: PickedModel | null | undefined
    state: Exclude<AiState, { phase: 'idle' }>
    onCancel: () => void
    onApply: () => void
    onEdit: () => void
    onRetry: () => void
    onSearchText: () => void
}) {
    const button = (pressed: boolean) =>
        cn(
            'inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[13px] whitespace-nowrap outline-none transition-colors focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]',
            pressed ? PRESSED : cn(CONTROL, 'text-brand-main-200 hover:bg-[var(--es-hover)] hover:text-brand-main-50'),
        )
    // Buttons keep focus in the input so the blur handler never fires.
    const keep = (e: { preventDefault: () => void }) => e.preventDefault()

    if (state.phase === 'writing') {
        return (
            <div className="px-2.5 pt-2 pb-2.5" aria-live="polite">
                <div className="flex items-baseline gap-2.5">
                    <span aria-hidden className="text-[12px] text-brand-main-450">
                        ✦
                    </span>
                    {/* Text and the usage note share one left edge, right of the icon. */}
                    <div className="min-w-0 flex-1">
                        <div className="flex items-baseline gap-3">
                            <span className="whitespace-nowrap text-[13px] text-brand-main-100">Writing a filter…</span>
                            <button
                                type="button"
                                className="ml-auto shrink-0 whitespace-nowrap text-[11.5px] text-brand-main-450 outline-none hover:text-brand-main-200"
                                onMouseDown={keep}
                                onClick={onCancel}
                            >
                                esc to cancel
                            </button>
                        </div>
                        <p data-slot="ai-usage-note" className="mt-0.5 truncate text-[11.5px] text-brand-main-450">
                            {usageNote(picked)}
                        </p>
                    </div>
                </div>
                <div aria-hidden className="mt-2.5 flex gap-1.5">
                    {[88, 120, 72].map((w) => (
                        <span key={w} className={cn('h-6 animate-pulse rounded-md', CONTROL)} style={{ width: w }} />
                    ))}
                </div>
            </div>
        )
    }

    if (state.phase === 'failed') {
        return (
            <div className="px-2.5 pt-2 pb-2.5" aria-live="polite">
                <div className="flex items-center gap-2.5">
                    <span aria-hidden className="text-[12px] text-brand-main-450">
                        ✦
                    </span>
                    <span className="text-[13px] text-brand-main-100">{state.message}</span>
                </div>
                <div className="mt-2.5 flex flex-wrap gap-1.5">
                    <button type="button" className={button(true)} onMouseDown={keep} onClick={onSearchText}>
                        <Search aria-hidden className="size-3.5" />
                        Search all text instead
                        <kbd className={KBD}>↵</kbd>
                    </button>
                    <button type="button" className={button(false)} onMouseDown={keep} onClick={onRetry}>
                        Try again
                    </button>
                </div>
            </div>
        )
    }

    const tokens = state.query.nodes.map(chipToken)
    return (
        <div className="px-2.5 pt-1.5 pb-2.5" aria-live="polite">
            <div className={cn(MENU_LABEL, 'truncate')}>Filter for “{state.text}”</div>
            <div className="flex flex-wrap gap-1">
                {tokens.map((token, i) => (
                    <span
                        key={`${token}-${i}`}
                        className={cn('inline-flex h-6 items-center rounded-md px-2 font-mono text-[12px] text-brand-main-100', CONTROL)}
                    >
                        {token}
                    </span>
                ))}
            </div>
            <p className="mt-2 text-[12.5px] text-brand-main-300">
                <span className="text-brand-main-450">Matches: </span>
                {describeEsql(state.query)}
            </p>
            <div className="mt-2.5 flex flex-wrap items-center gap-1.5">
                <button type="button" className={button(true)} onMouseDown={keep} onClick={onApply}>
                    Apply
                    <kbd className={KBD}>↵</kbd>
                </button>
                <button type="button" className={button(false)} onMouseDown={keep} onClick={onEdit}>
                    Edit
                    <kbd className={KBD}>⇥</kbd>
                </button>
                <button type="button" className={button(false)} onMouseDown={keep} onClick={onRetry}>
                    Try again
                </button>
                <span className="ml-auto whitespace-nowrap text-[11.5px] text-brand-main-450">esc to dismiss</span>
            </div>
            <p data-slot="ai-usage-note" className="mt-2 truncate text-[11.5px] text-brand-main-450">
                {picked ? `Written by ${picked.model} on your ${PROVIDER_NAMES[picked.provider.toLowerCase()] ?? picked.provider} key, using your tokens` : usageNote(picked)}
            </p>
        </div>
    )
}
