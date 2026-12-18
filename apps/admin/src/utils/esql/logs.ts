import type { RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import type { EsqlNode, EsqlQuery, PresetId } from './ast'
import type { EsqlField } from './fields'
import { parseEsql, type EsqlParseResult } from './parse'
import { PRESETS } from './presets'
import { serializeEsql } from './serialize'

type LogField = EsqlField & { read: (log: RequestLog) => string | number | undefined }

function field(id: string, label: string, type: EsqlField['type'], read: LogField['read'], aliases?: string[]): LogField {
    const ops: EsqlField['ops'] = [':', '=', '!=']
    if (type === 'string') ops.push('contains')
    return {
        id, label, type, read, aliases, family: 'attribute',
        ops: type === 'number' || type === 'duration' ? ['>', '>=', '<', '<=', '=', '!='] : ops,
    }
}

export const LOG_FIELDS: LogField[] = [
    field('status', 'Status', 'string', log => log.status === 'success' ? 'OK' : log.status),
    field('provider', 'Provider', 'string', log => log.provider),
    field('model', 'Model', 'string', log => log.servedModel || log.model),
    field('requested_model', 'Requested model', 'string', log => log.requestedModel),
    field('command', 'Command', 'string', log => log.commandType, ['command_type']),
    field('severity', 'Severity', 'string', log => log.severity),
    field('event', 'Log event', 'string', log => log.logEvent),
    field('input', 'Request text', 'string', log => log.requestText, ['request']),
    field('output', 'Response text', 'string', log => log.responseText, ['response']),
    field('duration', 'Duration', 'duration', log => Number(log.latencyMs), ['latency', 'latency_ms']),
    field('ttft', 'Time to first token', 'duration', log => log.streamingMetrics && Number(log.streamingMetrics.ttftMs)),
    field('tokens.total', 'Total tokens', 'number', log => Number(log.totalTokens), ['tokens']),
    field('tokens.input', 'Prompt tokens', 'number', log => Number(log.promptTokens), ['prompt_tokens']),
    field('tokens.output', 'Completion tokens', 'number', log => Number(log.completionTokens), ['completion_tokens']),
    field('cost', 'Cost (USD)', 'number', log => log.cost),
    field('stream', 'Streaming request', 'bool', log => String(log.stream)),
    field('fallback', 'Used fallback', 'bool', log => String(log.fallbackOccurred)),
    field('trace', 'Trace ID', 'string', log => log.traceId, ['trace_id', 'traceId']),
    field('span', 'Span ID', 'string', log => log.spanId, ['span_id', 'spanId']),
    field('correlation', 'Correlation ID', 'string', log => log.correlationId, ['correlation_id', 'correlationId']),
    { id: 'query', label: 'All text', type: 'string', family: 'column', ops: ['contains'], aliases: ['text'], read: () => undefined },
]
const byId = new Map(LOG_FIELDS.map(f => [f.id, f]))
export const LOG_PRESETS: PresetId[] = ['failed', 'slow', 'expensive', 'no_output']
export const LOG_EXAMPLES = [
    { q: 'status:error provider:openai', note: 'failed requests' },
    { q: 'duration>2s', note: 'slow requests' },
    { q: 'input contains "timeout"', note: 'request text' },
    { q: '@region:eu', note: 'custom column' },
]

export function logQuerySource(search: { q?: string; query?: string; status?: string }) {
    // Old saved views treated the entire query as literal text, including ESQL syntax.
    const value = search.query?.trim()
    const legacy = value ? serializeEsql({ nodes: [{ kind: 'predicate', scope: 'any', field: 'query', op: 'contains', value }] }) : ''
    return [search.q || legacy, search.status === 'error' ? 'failed' : ''].filter(Boolean).join(' ')
}

export function parseLogEsql(source: string): EsqlParseResult {
    const result = parseEsql(source, LOG_FIELDS)
    if (!result.ok) return result
    for (const node of result.query.nodes) {
        if (node.kind === 'preset' && !LOG_PRESETS.includes(node.id))
            return { ok: false, errors: [`Unsupported Logs preset: ${node.id}`] }
        if (node.kind === 'predicate') {
            if (node.scope !== 'any') return { ok: false, errors: ['Logs fields apply to individual requests.'] }
            if (node.value === '') return { ok: false, errors: [`Missing value for ${node.field}`] }
            if (byId.get(node.field)?.type === 'bool' && !/^(true|false)$/i.test(String(node.value)))
                return { ok: false, errors: [`Expected true or false for ${node.field}`] }
        }
    }
    return result
}

function textIncludes(log: RequestLog, needle: string) {
    return [log.correlationId, log.traceId, log.spanId, log.provider, log.model, log.requestedModel,
        log.servedModel, log.commandType, log.status, log.severity, log.logEvent, log.requestText,
        log.responseText, ...Object.values(log.customColumns)].some(v => v.toLowerCase().includes(needle))
}

function compileNode(node: EsqlNode): (log: RequestLog) => boolean {
    if (node.kind === 'preset') return compileLogQuery({ nodes: PRESETS[node.id].expand() })
    if (node.kind === 'exists') return log => Boolean(byId.get(node.field)?.read(log)) !== Boolean(node.negated)
    if (node.kind === 'sequence') return () => false
    const needle = String(node.value).toLowerCase()
    if (node.kind === 'text' || node.field === 'query') return log => textIncludes(log, needle)
    const key = node.field.slice('metadata.'.length)
    const read = node.field.startsWith('metadata.')
        ? (log: RequestLog) => typeof log.customColumns[key] === 'string' ? log.customColumns[key] : undefined
        : byId.get(node.field)!.read
    return log => {
        const value = read(log)
        if (value === undefined) return false
        if (typeof value === 'number' && typeof node.value === 'number') {
            switch (node.op) {
                case '>': return value > node.value
                case '>=': return value >= node.value
                case '<': return value < node.value
                case '<=': return value <= node.value
                case '!=': return value !== node.value
                default: return value === node.value
            }
        }
        const text = String(value).toLowerCase()
        if (node.op === 'contains') return text.includes(needle)
        return node.op === '!=' ? text !== needle : text === needle
    }
}

export function compileLogQuery(query: EsqlQuery) {
    const predicates = query.nodes.map(compileNode)
    return (log: RequestLog) => predicates.every(matches => matches(log))
}

// Only narrow on positive predicates over raw event fields. Free text can
// also match derived status, formatted payloads and tenant custom columns.
export function logSearchTerm(query: EsqlQuery): string | undefined {
    for (const node of query.nodes) {
        if (node.kind !== 'predicate' || node.op === '!=') continue
        if (['correlation', 'trace', 'span', 'provider', 'command', 'event'].includes(node.field))
            return String(node.value)
    }
}
