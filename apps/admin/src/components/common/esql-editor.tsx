import { useMemo, useRef, useState } from 'react'
import { replayMask } from '@/lib/replay-privacy'
import { CircleAlert, CircleCheck, CornerDownLeft, X } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { cn } from '@/lib/utils'
import { describeEsql, parseEsql } from '@/utils/esql'
import { LOG_EXAMPLES, LOG_FIELDS, parseLogEsql } from '@/utils/esql/logs'
import { EDITOR_EXAMPLES as EXAMPLES, EDITOR_FIELDS as FIELD_HINTS } from '@/utils/esql/examples'

/**
 * Freeform ESQL editor (Surface 2). A textarea with a syntax-highlight overlay,
 * live validation, and a read-only "Matches:" explanation. The escape hatch for
 * queries that outgrow the chip bar — you write ESQL directly.
 */

const KEYWORDS = new Set([
    'and',
    'exists',
    'contains',
    'sequence',
    'failed',
    'slow',
    'expensive',
    'no_output',
    'tool_error',
    'retry',
])

type Tok = { text: string; cls: string }

const KBD =
    'grid h-5 min-w-5 place-items-center rounded bg-[var(--es-control-bg)] px-1 font-sans text-[10.5px] text-brand-main-300 shadow-[0_0_0_0.5px_var(--es-edge)]'

const LEX = /(\s+)|("(?:\\.|[^"])*"|'(?:\\.|[^'])*')|(->|<=|>=|!=|[:=<>()])|([^\s:=<>()]+)/g

/** Tokenise for highlighting, preserving every character so the overlay aligns. */
function highlight(text: string): Tok[] {
    const toks: Tok[] = []
    const raw: { text: string; kind: 'ws' | 'str' | 'op' | 'word' }[] = []
    let m: RegExpExecArray | null
    LEX.lastIndex = 0
    while ((m = LEX.exec(text))) {
        if (m[1] != null) raw.push({ text: m[1], kind: 'ws' })
        else if (m[2] != null) raw.push({ text: m[2], kind: 'str' })
        else if (m[3] != null) raw.push({ text: m[3], kind: 'op' })
        else raw.push({ text: m[4], kind: 'word' })
    }
    raw.forEach((t, i) => {
        if (t.kind === 'ws') return toks.push({ text: t.text, cls: '' })
        if (t.kind === 'str') return toks.push({ text: t.text, cls: 'text-success' })
        if (t.kind === 'op') return toks.push({ text: t.text, cls: 'text-white/40 light:text-black/40' })
        // word: keyword, field (followed by an operator), or value
        const lower = t.text.toLowerCase()
        if (KEYWORDS.has(lower)) return toks.push({ text: t.text, cls: 'font-semibold text-brand-secondary-300' })
        let next = raw[i + 1]
        let j = i + 1
        while (next && next.kind === 'ws') next = raw[++j]
        if (next && next.kind === 'op') return toks.push({ text: t.text, cls: 'text-brand-secondary-300' })
        toks.push({ text: t.text, cls: 'text-white/90 light:text-black/90' })
    })
    return toks
}

export function EsqlEditor({
    initialValue,
    onApply,
    onClose,
    className,
    variant = 'compact',
    resource = 'traces',
}: {
    initialValue: string
    onApply: (esql: string) => boolean
    onClose: () => void
    className?: string
    /** compact: the editor alone. rich: with the field list and examples beside it. */
    variant?: 'compact' | 'rich'
    resource?: 'traces' | 'logs'
}) {
    const [value, setValue] = useState(initialValue)
    const overlayRef = useRef<HTMLDivElement>(null)
    const taRef = useRef<HTMLTextAreaElement>(null)

    const tokens = useMemo(() => highlight(value), [value])
    const logs = resource === 'logs'
    const parsed = useMemo(() => logs ? parseLogEsql(value) : parseEsql(value), [value, logs])
    const fields = logs ? LOG_FIELDS.map(f => f.id) : FIELD_HINTS
    const examples = logs ? LOG_EXAMPLES : EXAMPLES
    const explanation = parsed.ok ? describeEsql(parsed.query, logs ? 'Logs' : 'Traces') : null
    const errors = parsed.ok ? [] : parsed.errors

    const run = () => {
        if (onApply(value)) onClose()
    }

    const insert = (text: string) => {
        const ta = taRef.current
        const start = ta?.selectionStart ?? value.length
        const end = ta?.selectionEnd ?? value.length
        const before = value.slice(0, start)
        const pad = before && !/\s$/.test(before) ? ' ' : ''
        const next = `${before}${pad}${text}${value.slice(end)}`
        setValue(next)
        requestAnimationFrame(() => {
            if (!ta) return
            const at = start + pad.length + text.length
            ta.focus()
            ta.setSelectionRange(at, at)
        })
    }

    const editor = (
        <>
            <div
                ref={overlayRef}
                aria-hidden="true"
                {...replayMask}
                className="pointer-events-none absolute inset-0 overflow-auto whitespace-pre-wrap break-words px-3 py-3 font-mono text-[13px] leading-[1.7]"
            >
                {tokens.map((t, i) => (
                    <span key={i} className={t.cls}>
                        {t.text}
                    </span>
                ))}
                {'​'}
            </div>
            <textarea
                ref={taRef}
                value={value}
                spellCheck={false}
                autoFocus
                aria-label="Query"
                onScroll={(e) => {
                    if (overlayRef.current) {
                        overlayRef.current.scrollTop = e.currentTarget.scrollTop
                        overlayRef.current.scrollLeft = e.currentTarget.scrollLeft
                    }
                }}
                onChange={(e) => setValue(e.target.value)}
                onKeyDown={(e) => {
                    if (e.key === 'Enter' && !e.shiftKey) {
                        e.preventDefault()
                        run()
                    }
                    if (e.key === 'Escape') onClose()
                }}
                className="absolute inset-0 resize-none overflow-auto whitespace-pre-wrap break-words bg-transparent px-3 py-3 font-mono text-[13px] leading-[1.7] text-transparent caret-brand-secondary-500 outline-none"
            />
        </>
    )

    if (variant === 'rich') {
        return (
            <div
                className={cn(
                    'absolute top-full z-30 mt-1.5 overflow-hidden rounded-xl bg-[var(--es-sheet-bg,var(--color-brand-main-900))] shadow-[0_0_0_0.5px_var(--es-edge-strong),0_18px_48px_-12px_rgba(0,0,0,0.6)]',
                    className,
                )}
            >
                <div className="grid max-h-[65dvh] overflow-auto md:grid-cols-[minmax(0,1fr)_minmax(0,340px)]">
                    <div className="min-w-0 p-4">
                        <div className="relative h-28 rounded-lg bg-[var(--es-control-bg)] shadow-[0_0_0_1px_var(--color-brand-secondary-500)]">
                            {editor}
                        </div>
                        <p
                            className={cn(
                                'mt-2.5 flex items-start gap-2 text-[13px] leading-5',
                                errors.length > 0 ? 'text-danger' : 'text-brand-main-200',
                            )}
                        >
                            {errors.length > 0 ? (
                                <CircleAlert className="mt-0.5 size-3.5 shrink-0" aria-hidden />
                            ) : (
                                <CircleCheck className="mt-0.5 size-3.5 shrink-0 text-success" aria-hidden />
                            )}
                            {errors.length > 0 ? (
                                <span>{errors.join(' · ')}</span>
                            ) : (
                                <span>
                                    <span className="text-brand-main-450">Matches</span>{' '}
                                    {explanation ? explanation[0].toLowerCase() + explanation.slice(1) : null}
                                </span>
                            )}
                        </p>
                    </div>
                    <div className="min-w-0 border-l border-[var(--es-edge)] p-4">
                        <div className="text-xs text-brand-main-450">Fields</div>
                        <div className="mt-2 flex flex-wrap gap-1">
                            {fields.map((f) => (
                                <button
                                    key={f}
                                    type="button"
                                    onMouseDown={(e) => e.preventDefault()}
                                    onClick={() => insert(`${f}${logs && LOG_FIELDS.find(field => field.id === f)?.ops.includes('>') ? '>' : ':'}`)}
                                    className="h-6 rounded-md bg-[var(--es-control-bg)] px-1.5 font-mono text-[12px] text-brand-main-200 outline-none transition-colors hover:bg-[var(--es-hover)] hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                                >
                                    {f}
                                </button>
                            ))}
                        </div>
                        <div className="mt-4 text-xs text-brand-main-450">Examples</div>
                        <ul className="mt-1.5 flex flex-col">
                            {examples.map((ex) => (
                                <li key={ex.q}>
                                    <button
                                        type="button"
                                        onMouseDown={(e) => e.preventDefault()}
                                        onClick={() => setValue(ex.q)}
                                        className="flex h-7 w-full min-w-0 items-center gap-2 rounded-md px-1.5 -mx-1.5 text-left outline-none transition-colors hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
                                    >
                                        <code className="truncate font-mono text-[12px] text-brand-main-100">{ex.q}</code>
                                        <span className="shrink-0 text-xs text-brand-main-450">{ex.note}</span>
                                    </button>
                                </li>
                            ))}
                        </ul>
                    </div>
                </div>
                <div className="flex h-12 items-center gap-2 border-t border-[var(--es-edge)] px-4 text-xs text-brand-main-450">
                    <kbd className={KBD}>⏎</kbd> run
                    <kbd className={cn(KBD, 'ml-2')}>⇧⏎</kbd> new line
                    <kbd className={cn(KBD, 'ml-2')}>esc</kbd> close
                    <span className="flex-1" />
                    <Button variant="transparent" size="sm" onMouseDown={(e) => e.preventDefault()} onClick={onClose}>
                        Cancel
                    </Button>
                    <Button size="sm" disabled={errors.length > 0} onMouseDown={(e) => e.preventDefault()} onClick={run}>
                        Run query
                    </Button>
                </div>
            </div>
        )
    }

    return (
        <div
            className={cn(
                'absolute left-0 top-full z-30 mt-1 w-full overflow-hidden rounded border border-brand-secondary-500/50 bg-brand-main-900 shadow-xl light:bg-white',
                className,
            )}
        >
            <div className="flex items-center gap-2 border-b border-brand-main-700/70 px-3 py-2">
                <span className="font-mono text-[10px] uppercase tracking-[0.16em] text-white/35">ESQL editor</span>
                <div className="ml-auto" />
                <Button
                    variant="ghost"
                    aria-label="Close editor"
                    className="text-white/40"
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={onClose}
                >
                    <X className="size-3.5" />
                </Button>
            </div>

            <div className="relative h-40">{editor}</div>

            {errors.length > 0 ? (
                <div className="flex items-start gap-2 border-t border-brand-main-700/70 bg-danger-surface/60 px-3 py-2 text-[12px] text-danger">
                    <span className="mt-px font-mono text-[10px] uppercase tracking-[0.14em]">Error</span>
                    <span>{errors.join(' · ')}</span>
                </div>
            ) : (
                <div className="flex items-start gap-2 border-t border-brand-main-700/70 px-3 py-2">
                    <span className="mt-px rounded bg-brand-main-800 px-1.5 py-0.5 font-mono text-[9.5px] uppercase tracking-[0.14em] text-white/35">Matches</span>
                    <span className="text-[12.5px] text-white/55 light:text-black/55">{explanation}</span>
                </div>
            )}

            <div className="flex items-center gap-2 border-t border-brand-main-700/70 px-3 py-2">
                <Button
                    disabled={errors.length > 0}
                    onMouseDown={(e) => e.preventDefault()}
                    onClick={run}
                >
                    Run filter
                    <CornerDownLeft className="size-3" />
                </Button>
                <div className="ml-auto font-mono text-[11px] text-white/30">
                    <span className="text-white/50">⏎</span> run · <span className="text-white/50">⇧⏎</span> newline · <span className="text-white/50">esc</span> close
                </div>
            </div>
        </div>
    )
}
