import type { EsqlNode, EsqlQuery, PresetId } from './ast'
import { compileToClauses } from './clauses'
import { EDITOR_EXAMPLES } from './examples'
import { ESQL_FIELDS, findField } from './fields'
import { parseEsql } from './parse'
import { PRESETS } from './presets'
import { serializeEsql } from './serialize'

/**
 * AI-written filters: turn plain words ("failed claude calls slower than 2s")
 * into one line of ESQL. The model only proposes text; everything shown or
 * applied comes from parseEsql -> serializeEsql, and the explanation comes from
 * describeEsql, never from the model.
 *
 * This module is pure (no network) so the prompt, the output cleaning and the
 * retry loop are unit-tested with a mocked completion.
 */

export type AiFilterMessage = { role: 'system' | 'user' | 'assistant'; text: string }

/** One completion: messages in, the model's raw text out. Throws on network/abort. */
export type AiFilterComplete = (messages: AiFilterMessage[], signal?: AbortSignal) => Promise<string>

/**
 * Values the model may map words onto ("claude" -> a real model id). Only the
 * typed model and provider columns of loaded traces go here: never user ids,
 * session ids, tags, trace names, metadata or trace content.
 */
export type AiFilterContext = {
    models?: string[]
    providers?: string[]
}

export type AiFilterResult =
    | { ok: true; esql: string; query: EsqlQuery }
    | { ok: false; reason: 'none' | 'invalid'; errors: string[] }

/** Longest request we send; anything longer is a paste, not a filter request. */
export const MAX_REQUEST_CHARS = 300
const MAX_CONTEXT_VALUES = 25
// Model/provider ids only: letters, digits and a few separators. Anything else
// (spaces, quotes, newlines) is dropped so a crafted value can't smuggle
// instructions into the prompt.
const SAFE_VALUE = /^[\w.:/@+-]{1,80}$/

// ESQL operators and keywords that mean the user is already writing ESQL.
const OPERATOR_CHARS = /[:=<>@()]/

/**
 * True when the draft reads as plain words rather than ESQL: two or more
 * words, none carrying a field operator, and at least one word that isn't a
 * preset id. "failed claude calls slower than 2s" qualifies even though
 * "failed" is a preset on its own; "status:error slow" does not.
 */
export function isPlainWords(draft: string): boolean {
    const words = draft.trim().split(/\s+/).filter(Boolean)
    if (words.length < 2) return false
    if (words.some((w) => OPERATOR_CHARS.test(w))) return false
    // "duration > 2s", "tool.error exists", "query contains x": a field name
    // followed by an operator or keyword is ESQL, not prose.
    for (let i = 0; i < words.length - 1; i++) {
        const next = words[i + 1].toLowerCase()
        if ((next === 'exists' || next === 'contains') && findField(words[i])) return false
    }
    return words.some((w) => !Object.hasOwn(PRESETS, w.toLowerCase()))
}

/** Unique, charset-restricted, capped list of context values. */
export function sanitizeContextValues(values: Iterable<string | undefined | null>): string[] {
    const out: string[] = []
    const seen = new Set<string>()
    for (const raw of values) {
        const v = (raw ?? '').trim()
        if (!v || seen.has(v) || !SAFE_VALUE.test(v)) continue
        seen.add(v)
        out.push(v)
        if (out.length >= MAX_CONTEXT_VALUES) break
    }
    return out
}

/**
 * True when every node of the query reaches the traces list, either as a flat
 * list param or as a span clause. Nodes the backend can't run yet (tier-2
 * presets, fallback.attempt) are dropped silently by the list, so a filter
 * containing them would preview one thing and apply another.
 */
export function filtersEverything(query: EsqlQuery): boolean {
    return compileToClauses(query).unsupported.length === 0
}

function sampleNode(f: (typeof ESQL_FIELDS)[number]): EsqlNode {
    if (f.ops.includes('exists')) return { kind: 'exists', scope: 'any', field: f.id }
    if (f.ops.includes('contains')) return { kind: 'predicate', scope: 'any', field: f.id, op: 'contains', value: 'x' }
    if (f.type === 'number' || f.type === 'duration')
        return { kind: 'predicate', scope: 'any', field: f.id, op: '>', value: 1 }
    return { kind: 'predicate', scope: 'any', field: f.id, op: ':', value: 'x' }
}

/** Fields and presets the model may use: only those that actually filter. */
export const AI_FIELDS = ESQL_FIELDS.filter((f) => filtersEverything({ nodes: [sampleNode(f)] }))
export const AI_PRESETS = (Object.keys(PRESETS) as PresetId[]).filter((id) =>
    filtersEverything({ nodes: [{ kind: 'preset', id }] }),
)

function fieldLine(f: (typeof ESQL_FIELDS)[number]): string {
    const ops = f.ops.join(' ')
    const aliases = f.aliases?.length ? `; aliases ${f.aliases.join(', ')}` : ''
    const values = f.suggestValues?.length ? `; values ${f.suggestValues.join(', ')}` : ''
    return `- ${f.id} (${f.label}, ${f.type}): ops ${ops}${values}${aliases}`
}

function presetLine(id: string): string {
    const preset = PRESETS[id as keyof typeof PRESETS]
    return `- ${id}: ${serializeEsql({ nodes: preset.expand() })}`
}

const NL_EXAMPLES: { say: string; esql: string }[] = [
    { say: 'errors from gpt-4o slower than 3 seconds', esql: 'status:error model:gpt-4o duration > 3s' },
    { say: 'cheap successful runs on openai', esql: 'status:ok provider:openai cost < 0.01' },
    { say: 'expensive traces that used a sandbox', esql: 'expensive has:sandbox' },
    { say: 'traces that mention a refund', esql: 'query contains refund' },
    { say: 'calls where the search tool failed', esql: 'tool.name:search tool.error exists' },
    { say: 'what is the capital of france', esql: 'NONE' },
]

/** The system prompt: grammar, fields, presets, examples, and known values. */
export function buildFilterSystemPrompt(context: AiFilterContext = {}): string {
    const models = sanitizeContextValues(context.models ?? [])
    const providers = sanitizeContextValues(context.providers ?? [])
    const known: string[] = []
    if (models.length) known.push(`- model: ${models.join(', ')}`)
    if (providers.length) known.push(`- provider: ${providers.join(', ')}`)

    return [
        'You translate a plain-English request into ONE line of ESQL, the filter language for an LLM-observability traces list.',
        'Reply with the ESQL line only: no prose, no explanation, no code fences, no backticks, no quotes around the line.',
        '',
        'Grammar:',
        '- Clauses are separated by spaces and are all ANDed. There is no OR, NOT or parentheses.',
        '- String fields: field:value. Quote values containing spaces: model:"my model".',
        '- Number and duration fields: field > n, field >= n, field < n, field <= n.',
        '- Durations take a unit: 500ms, 2s, 5m, 1h. Cost is in US dollars, written without $ (cost > 0.05).',
        '- Bool fields: field exists.',
        '- Text fields: field contains value. For free-text search use query contains "words".',
        '- Metadata: @key:value.',
        '- Status values are OK and ERROR (status:error means failed).',
        '- A preset is a bare word that stands for a filter.',
        '',
        'Fields:',
        ...AI_FIELDS.map(fieldLine),
        '',
        'Presets:',
        ...AI_PRESETS.map(presetLine),
        '',
        'Rules:',
        '- Use only the fields and presets above. Never output bare words that are not presets.',
        '- Ignore time-range words (today, yesterday, last hour, this week): the time range is set elsewhere.',
        '- Prefer an explicit threshold the user gives (slower than 2s -> duration > 2s) over a preset.',
        '- If exactly one known model id contains the user’s model word, use model:<that id> (sonnet -> model:claude-sonnet-4-6 when that is the only sonnet).',
        '- Otherwise, for a model family (claude, gpt, gemini), filter by provider (anthropic, openai, google).',
        '- Use known values below when one clearly matches the user’s word; otherwise use the user’s word as written.',
        '- If the request cannot be expressed as a filter, reply with NONE.',
        '',
        ...(known.length ? ['Known values in the loaded traces:', ...known, ''] : []),
        'Examples of valid ESQL:',
        // Only examples the checker below would accept (the sequence example
        // uses "->", which isn't a filter here).
        ...EDITOR_EXAMPLES.filter((e) => checkGeneratedLine(e.q).ok).map((e) => `- ${e.q}    (${e.note})`),
        '',
        'Requests and replies:',
        ...NL_EXAMPLES.map((e) => `Request: ${e.say}\nReply: ${e.esql}`),
    ].join('\n')
}

/** The user turn for a request. */
export function buildFilterRequest(text: string): string {
    return `Request: ${text.trim().slice(0, MAX_REQUEST_CHARS)}\nReply:`
}

/**
 * Reduce a model reply to one candidate line: unwrap a code fence, take the
 * first non-empty line, drop surrounding backticks and a leading
 * "ESQL:"/"Reply:" label.
 */
export function cleanModelOutput(raw: string): string {
    let s = (raw ?? '').trim()
    const fenced = s.match(/```[\w-]*[ \t]*\n?([\s\S]*?)```/)
    if (fenced) s = fenced[1]
    else s = s.replace(/^```[\w-]*/, '')
    const line =
        s
            .split(/\r?\n/)
            .map((l) => l.trim())
            .find((l) => l && !/^```/.test(l)) ?? ''
    const unlabelled = line
        .replace(/^`+|`+$/g, '')
        .replace(/^(?:esql|reply|filter)\s*:\s+/i, '')
        .trim()
    // A whole reply wrapped in one pair of quotes would tokenize as a single
    // token ("status:error duration > 2s" -> status = 'error duration > 2s').
    const wrapped = unlabelled.match(/^(["'])(.*)\1$/)
    return wrapped && !wrapped[2].includes(wrapped[1]) ? wrapped[2].trim() : unlabelled
}

type Checked =
    | { ok: true; esql: string; query: EsqlQuery }
    | { ok: false; none: boolean; errors: string[] }

/**
 * Validate one cleaned line. It must parse, and must not contain bare words:
 * prose like "Here is your filter" parses as text nodes, so a parse alone
 * proves nothing.
 */
export function checkGeneratedLine(line: string): Checked {
    if (!line) return { ok: false, none: false, errors: ['The reply was empty.'] }
    // "NONE", "none.", "None, that isn't a filter": any reply that opens with the word.
    if (/^["'`*]*none\b/i.test(line)) return { ok: false, none: true, errors: [] }
    const parsed = parseEsql(line)
    if (!parsed.ok) return { ok: false, none: false, errors: parsed.errors }
    const bare = parsed.query.nodes.filter((n) => n.kind === 'text').map((n) => (n as { value: string }).value)
    if (bare.length > 0) {
        return {
            ok: false,
            none: false,
            errors: [`Bare words are not filters (${bare.join(' ')}); use a field, a preset, or query contains "words".`],
        }
    }
    if (parsed.query.nodes.length === 0) return { ok: false, none: false, errors: ['The reply had no clauses.'] }
    const dropped = compileToClauses(parsed.query).unsupported
    if (dropped.length > 0) {
        return {
            ok: false,
            none: false,
            errors: [`Not supported as filters: ${serializeEsql({ nodes: dropped })}. Use only the listed fields and presets.`],
        }
    }
    const esql = serializeEsql(parsed.query)
    // The canonical form must parse back to itself before it's offered.
    const again = parseEsql(esql)
    if (!again.ok) return { ok: false, none: false, errors: again.errors }
    return { ok: true, esql, query: again.query }
}

/**
 * Ask the model for a filter, retrying once with the parser's errors. Network
 * and abort errors from `complete` propagate to the caller.
 */
export async function writeFilter({
    text,
    complete,
    context,
    signal,
}: {
    text: string
    complete: AiFilterComplete
    context?: AiFilterContext
    signal?: AbortSignal
}): Promise<AiFilterResult> {
    const messages: AiFilterMessage[] = [
        { role: 'system', text: buildFilterSystemPrompt(context) },
        { role: 'user', text: buildFilterRequest(text) },
    ]
    let errors: string[] = []
    for (let attempt = 0; attempt < 2; attempt++) {
        const raw = await complete(messages, signal)
        const line = cleanModelOutput(raw)
        const checked = checkGeneratedLine(line)
        if (checked.ok) return checked
        if (checked.none) return { ok: false, reason: 'none', errors: [] }
        errors = checked.errors
        messages.push(
            { role: 'assistant', text: line.slice(0, 300) || '(empty)' },
            {
                role: 'user',
                text: `That is not valid ESQL: ${errors.join('; ')}\nReply with one corrected line of ESQL only, or NONE.`,
            },
        )
    }
    return { ok: false, reason: 'invalid', errors }
}
