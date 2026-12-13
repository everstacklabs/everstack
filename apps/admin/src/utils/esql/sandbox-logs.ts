/**
 * ESQL for sandbox logs: the dialect the Logs tab's filter bar speaks, and
 * its compilation to the history API's filter (docs/design/sandbox-log-history.md,
 * "ESQL fields").
 *
 * Unlike Traces and Logs, every field is written with `@` (`@stream:stderr`),
 * `-` negates the next term, terms side by side are AND, and `OR` separates
 * alternatives. AND binds tighter than OR; there are no parentheses.
 *
 * The result is the wire shape the gateway takes: a disjunction of
 * conjunctions, `[[{field, op, value}, ...], ...]`, every value a string.
 * The server matches whole blocks, so a hit on one output line returns the
 * command it came from; the same compiled filter also runs on live rows here.
 */

export type SandboxLogOp = '=' | '!=' | '>' | '>=' | '<' | '<=' | 'contains' | 'not_contains'

export type SandboxLogClause = { field: string; op: SandboxLogOp; value: string }

/** Groups are ORed; clauses inside a group are ANDed. Empty matches everything. */
export type SandboxLogFilter = SandboxLogClause[][]

type FieldKind = 'keyword' | 'string' | 'number'

export type SandboxLogSource = 'exec' | 'lifecycle' | 'shell' | 'app' | 'process' | 'automation'

export type SandboxLogField = {
    /** Written after `@`. */
    name: string
    description: string
    kind: FieldKind
    /** Every value the field can take, for keyword fields. */
    values?: { value: string; description: string }[]
}

/**
 * The status tone a value suggestion is drawn in, matching the log rows:
 * stderr, errors and failed exits in danger, a clean exit in success, events
 * in info and API rows in warning (the row badges). Others stay neutral.
 */
export function sandboxLogValueTone(field: string, value: string): 'danger' | 'warning' | 'success' | 'info' | undefined {
    switch (field) {
        case 'stream':
            return value === 'stderr' ? 'danger' : value === 'system' ? 'info' : undefined
        case 'source':
            return value === 'exec' ? 'warning' : undefined
        case 'level':
            return value === 'error' ? 'danger' : value === 'info' ? 'info' : undefined
        case 'exit_code':
            if (!/^-?\d+$/.test(value)) return undefined
            return Number(value) === 0 ? 'success' : 'danger'
    }
    return undefined
}

export const SANDBOX_LOG_FIELDS: SandboxLogField[] = [
    {
        name: 'stream',
        description: 'Output stream: stdout, stderr, system or exit',
        kind: 'keyword',
        values: [
            { value: 'stdout', description: 'Standard output' },
            { value: 'stderr', description: 'Standard error' },
            { value: 'system', description: 'Commands and sandbox events' },
            { value: 'exit', description: 'Exit status lines' },
        ],
    },
    {
        name: 'source',
        description: 'Where the log came from',
        kind: 'keyword',
        values: [
            { value: 'exec', description: 'A command run through the Exec API or an agent' },
            { value: 'lifecycle', description: 'A sandbox event, like created or stopped' },
            { value: 'shell', description: 'The interactive shell' },
            { value: 'app', description: 'Output from a deployed app' },
            { value: 'process', description: 'A process session command' },
            { value: 'automation', description: 'Scheduled and webhook runs, including skips' },
        ],
    },
    { name: 'command', description: 'The command line that produced the output', kind: 'string' },
    { name: 'exit_code', description: 'Exit code of the command; supports > and <', kind: 'number' },
    { name: 'session', description: 'Sandbox session id the command ran in', kind: 'string' },
    {
        name: 'level',
        description: 'error for stderr, failed commands and error events',
        kind: 'keyword',
        values: [
            { value: 'error', description: 'stderr, failed commands, error events' },
            { value: 'info', description: 'Everything else' },
        ],
    },
]

const FIELDS = new Map(SANDBOX_LOG_FIELDS.map((f) => [f.name, f]))

// The gateway's limits (internal/sandbox/loghistory/filter.go).
export const MAX_FILTER_GROUPS = 8
export const MAX_FILTER_TERMS = 16
export const MAX_VALUE_BYTES = 512

export type SandboxLogParse = { ok: true; filter: SandboxLogFilter } | { ok: false; error: string }

/** `quoteAt` is where the first quoted run starts in `text`, or -1. */
type Token = { text: string; quoteAt: number }

/** Splits on whitespace outside quotes. A quoted run keeps its spaces. */
function tokenize(input: string): { tokens: Token[]; error?: string } {
    const tokens: Token[] = []
    let current = ''
    let quoteAt = -1
    let quote: string | null = null
    let started = false
    for (const ch of input) {
        if (quote) {
            if (ch === quote) quote = null
            else current += ch
            continue
        }
        if (ch === '"' || ch === "'") {
            quote = ch
            if (quoteAt < 0) quoteAt = current.length
            started = true
            continue
        }
        if (/\s/.test(ch)) {
            if (started) tokens.push({ text: current, quoteAt })
            current = ''
            quoteAt = -1
            started = false
            continue
        }
        current += ch
        started = true
    }
    if (quote) return { tokens, error: 'A quote is not closed' }
    if (started) tokens.push({ text: current, quoteAt })
    return { tokens }
}

const FIELD_RE = /^@([A-Za-z_][\w.]*)(?:(!=|>=|<=|:|=|>|<)([\s\S]*))?$/

/** The closest field name for a typo, or null. */
function nearestField(name: string): string | null {
    const n = name.toLowerCase()
    let best: string | null = null
    let bestDistance = 3
    for (const f of SANDBOX_LOG_FIELDS) {
        if (f.name.startsWith(n) || n.startsWith(f.name)) return f.name
        const d = editDistance(n, f.name)
        if (d < bestDistance) {
            best = f.name
            bestDistance = d
        }
    }
    return best
}

function editDistance(a: string, b: string): number {
    let prev = Array.from({ length: b.length + 1 }, (_, i) => i)
    for (let i = 1; i <= a.length; i++) {
        const next = [i]
        for (let j = 1; j <= b.length; j++) {
            next[j] = Math.min(prev[j] + 1, next[j - 1] + 1, prev[j - 1] + (a[i - 1] === b[j - 1] ? 0 : 1))
        }
        prev = next
    }
    return prev[b.length]
}

function valueBytes(value: string): number {
    return new TextEncoder().encode(value).length
}

function compileField(name: string, rawOp: string, value: string, negated: boolean): SandboxLogClause | string {
    const field = FIELDS.get(name.toLowerCase())
    if (!field) {
        const near = nearestField(name)
        return `Unknown field @${name}.${near ? ` Did you mean @${near}?` : ''}`
    }
    if (value === '') return `@${field.name} needs a value`
    const comparison = rawOp === '>' || rawOp === '>=' || rawOp === '<' || rawOp === '<='

    if (field.kind === 'number') {
        if (!/^-?\d+$/.test(value.trim())) return `@${field.name} needs a whole number`
        if (comparison) {
            if (negated) return `"-" cannot negate a comparison; write @${field.name} with the opposite operator`
            return { field: field.name, op: rawOp as SandboxLogOp, value: value.trim() }
        }
        const equal = rawOp !== '!='
        return { field: field.name, op: equal !== negated ? '=' : '!=', value: value.trim() }
    }

    if (comparison) return `@${field.name} takes : or != (not ${rawOp})`

    if (field.kind === 'keyword') {
        const v = value.trim().toLowerCase()
        if (field.values && !field.values.some((x) => x.value === v)) {
            const names = field.values.map((x) => x.value)
            return `@${field.name} is one of ${names.slice(0, -1).join(', ')} or ${names[names.length - 1]}`
        }
        const equal = rawOp !== '!='
        return { field: field.name, op: equal !== negated ? '=' : '!=', value: v }
    }

    // command and session: `:` is a substring match, `=` exact.
    if (rawOp === ':') return { field: field.name, op: negated ? 'not_contains' : 'contains', value }
    const equal = rawOp === '='
    return { field: field.name, op: equal !== negated ? '=' : '!=', value }
}

/** Parses sandbox-log ESQL into the history API's filter. */
export function parseSandboxLogQuery(input: string): SandboxLogParse {
    const { tokens, error } = tokenize(input.trim())
    if (error) return { ok: false, error }
    const groups: SandboxLogFilter = [[]]
    let terms = 0
    // "AND" or "OR" was just read, so a term must follow.
    let pendingJoin: string | null = null

    for (const token of tokens) {
        if (token.quoteAt < 0 && (token.text === 'OR' || token.text === 'AND')) {
            const current = groups[groups.length - 1]
            if (current.length === 0 || pendingJoin) return { ok: false, error: `${token.text} needs a filter on both sides` }
            if (token.text === 'OR') groups.push([])
            pendingJoin = token.text
            continue
        }
        let text = token.text
        // Unquoted characters before the first quote can carry syntax.
        let plain = token.quoteAt < 0 ? text.length : token.quoteAt
        let negated = false
        if (plain > 0 && text.startsWith('-') && text.length > 1) {
            negated = true
            text = text.slice(1)
            plain -= 1
        } else if (token.quoteAt < 0 && text === '-') {
            return { ok: false, error: '"-" needs a term right after it, like -@stream:system' }
        }

        let clause: SandboxLogClause | string
        const m = plain > 0 ? FIELD_RE.exec(text) : null
        // The operator must sit before any quoted run: @command="a b".
        if (m && m[2] !== undefined && 1 + m[1].length + m[2].length > plain) return { ok: false, error: `Put quotes around the value only: @${m[1]}${m[2]}"..."` }
        if (m) {
            if (m[2] === undefined) return { ok: false, error: `@${m[1]} needs an operator and a value, like @${m[1]}:value` }
            clause = compileField(m[1], m[2], m[3], negated)
        } else if (plain > 0 && text.startsWith('@')) {
            return { ok: false, error: `Field names start with a letter: ${text}` }
        } else {
            clause = { field: 'text', op: negated ? 'not_contains' : 'contains', value: text }
        }
        if (typeof clause === 'string') return { ok: false, error: clause }
        if (valueBytes(clause.value) > MAX_VALUE_BYTES) return { ok: false, error: `A value is longer than ${MAX_VALUE_BYTES} bytes` }
        terms += 1
        if (terms > MAX_FILTER_TERMS) return { ok: false, error: `A filter can have at most ${MAX_FILTER_TERMS} terms` }
        groups[groups.length - 1].push(clause)
        pendingJoin = null
    }
    if (pendingJoin) return { ok: false, error: `${pendingJoin} needs a filter on both sides` }
    if (groups.length > MAX_FILTER_GROUPS) return { ok: false, error: `A filter can have at most ${MAX_FILTER_GROUPS} OR alternatives` }
    const filter = groups.filter((g) => g.length > 0)
    return { ok: true, filter }
}

/**
 * Adds `term` to the query, or takes it out when it is already there as a
 * whole term. Used by the quick filters.
 */
export function toggleQueryTerm(query: string, term: string): string {
    const parts = query.trim().split(/\s+/).filter(Boolean)
    const at = parts.indexOf(term)
    if (at >= 0) {
        parts.splice(at, 1)
        // Drop a joiner left dangling at either end or doubled up.
        const out: string[] = []
        for (const p of parts) {
            const joiner = p === 'AND' || p === 'OR'
            const prev = out[out.length - 1]
            if (joiner && (out.length === 0 || prev === 'AND' || prev === 'OR')) continue
            out.push(p)
        }
        while (out.length && (out[out.length - 1] === 'AND' || out[out.length - 1] === 'OR')) out.pop()
        return out.join(' ')
    }
    return [...parts, term].join(' ')
}

export function hasQueryTerm(query: string, term: string): boolean {
    return query.trim().split(/\s+/).includes(term)
}

/** What one live or history row offers a filter clause. */
export type MatchableBlock = {
    streams: readonly string[]
    source: SandboxLogSource
    command: string | null
    exitCode: number | null
    session: string | null
    level: 'info' | 'error'
    lines: readonly string[]
}

function clauseHolds(block: MatchableBlock, c: SandboxLogClause): boolean {
    const v = c.value
    switch (c.field) {
        case 'stream':
            return block.streams.includes(v)
        case 'source':
            return block.source === v
        case 'level':
            // A block is "error" when any of its rows is.
            return v === 'error' ? block.level === 'error' : true
        case 'command':
        case 'session': {
            const have = c.field === 'command' ? block.command : block.session
            if (have == null) return false
            if (c.op === 'contains' || c.op === 'not_contains') return have.toLowerCase().includes(v.toLowerCase())
            return have === v
        }
        case 'exit_code': {
            if (block.exitCode == null) return false
            const n = Number(v)
            switch (c.op) {
                case '>': return block.exitCode > n
                case '>=': return block.exitCode >= n
                case '<': return block.exitCode < n
                case '<=': return block.exitCode <= n
                default: return block.exitCode === n
            }
        }
        case 'text': {
            const needle = v.toLowerCase()
            return block.lines.some((l) => l.toLowerCase().includes(needle))
        }
        default:
            return false
    }
}

/**
 * Runs a filter on one block the way the gateway does: a positive clause
 * holds when some row matches, a negated one when no row does.
 */
export function matchesSandboxLogFilter(block: MatchableBlock, filter: SandboxLogFilter): boolean {
    if (filter.length === 0) return true
    return filter.some((group) =>
        group.every((c) => {
            const negated = c.op === '!=' || c.op === 'not_contains'
            const holds = clauseHolds(block, c)
            return negated ? !holds : holds
        }),
    )
}
