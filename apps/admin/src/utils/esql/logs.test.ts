import type { RequestLog } from '@everstack/proto/everstack/logs/v1/logs_pb'
import { describe, expect, it } from 'vitest'
import { compileLogQuery, logSearchTerm, LOG_EXAMPLES, logQuerySource, parseLogEsql } from './logs'
import { serializeEsql } from './serialize'

const log: RequestLog = {
    $typeName: 'everstack.logs.v1.RequestLog', correlationId: 'log-1', traceId: 'trace-1', spanId: 'span-1',
    commandType: 'chat', firstTimestamp: '', requestedModel: '', servedModel: '', attemptedModels: [],
    promptTokens: 0n, completionTokens: 0n, severity: 'error', logEvent: '', payload: '',
    tenantId: '', tenantType: '', responseText: '', fallbackOccurred: false, attemptCount: 1, functionExecutions: [],
    status: 'error', provider: 'openai', model: 'gpt-4o', latencyMs: 2100n, totalTokens: 400n,
    cost: 0.12, stream: true, requestText: "Can't connect to status:error", customColumns: { region: 'EU' },
}

function compile(source: string) {
    const parsed = parseLogEsql(source)
    if (!parsed.ok) throw new Error(parsed.errors.join(', '))
    expect(parseLogEsql(serializeEsql(parsed.query))).toEqual(parsed)
    return compileLogQuery(parsed.query)
}

describe('Logs ESQL', () => {
    it.each([
        ['failed provider:OPENAI duration>2s tokens>=400 @region:eu', true],
        ['status:success', false],
        ['status:ok', false],
        ['model!=gpt-4o', false],
        ['duration<=2100ms cost=0.12 stream:true', true],
        ['expensive no_output', true],
        ['@missing:value', false],
        ['ttft<=1ms', false],
        ['input contains "connect to" EU', true],
        ['provider:openai tokens<400', false],
    ] as const)('evaluates %s', (query, expected) => expect(compile(query)(log)).toBe(expected))

    it.each(['tool.name:search', 'root.status:error', 'tool_error', 'duration>soon', 'tokens>', 'stream:sometimes', 'provider:'])(
        'rejects %s', source => expect(parseLogEsql(source).ok).toBe(false),
    )
    it.each(LOG_EXAMPLES)('runs the editor example $q', ({ q }) => expect(() => compile(q)(log)).not.toThrow())
    it.each(["Can't", 'status:error', 'connect to', 'AND'])('preserves legacy literal %s', query => {
        const source = logQuerySource({ query, status: 'error' })
        const matches = compile(source)
        expect(matches({ ...log, status: 'error', requestText: query })).toBe(true)
        expect(matches({ ...log, status: 'success', requestText: query })).toBe(false)
    })
})

it.each([
    ['failed provider:openai duration>2s', 'openai'],
    ['provider!=openai trace:abcdef', 'abcdef'],
    ['status:error @region:eu', undefined],
    ['success', undefined],
] as const)('only sends safe search terms for %s', (source, term) => {
    const parsed = parseLogEsql(source)
    if (!parsed.ok) throw new Error(parsed.errors.join(', '))
    expect(logSearchTerm(parsed.query)).toBe(term)
})
