import { describe, expect, it } from 'vitest'
import { hasQueryTerm, matchesSandboxLogFilter, parseSandboxLogQuery, toggleQueryTerm, type MatchableBlock } from './sandbox-logs'

const ok = (q: string) => {
    const r = parseSandboxLogQuery(q)
    if (!r.ok) throw new Error(r.error)
    return r.filter
}
const err = (q: string) => {
    const r = parseSandboxLogQuery(q)
    if (r.ok) throw new Error(`expected an error for ${q}`)
    return r.error
}

describe('parseSandboxLogQuery', () => {
    it('accepts new history sources in an OR filter', () => {
        expect(ok('@source:app OR @source:process OR @source:automation')).toEqual([
            [{ field: 'source', op: '=', value: 'app' }],
            [{ field: 'source', op: '=', value: 'process' }],
            [{ field: 'source', op: '=', value: 'automation' }],
        ])
    })

    it('reads an empty query as no filter', () => {
        expect(ok('')).toEqual([])
        expect(ok('   ')).toEqual([])
    })

    it('compiles fields, free text and negation', () => {
        expect(ok('@stream:stderr timeout -@source:lifecycle -"not found"')).toEqual([
            [
                { field: 'stream', op: '=', value: 'stderr' },
                { field: 'text', op: 'contains', value: 'timeout' },
                { field: 'source', op: '!=', value: 'lifecycle' },
                { field: 'text', op: 'not_contains', value: 'not found' },
            ],
        ])
    })

    it('splits OR groups with AND binding tighter', () => {
        expect(ok('@exit_code>0 OR @level:error AND npm')).toEqual([
            [{ field: 'exit_code', op: '>', value: '0' }],
            [
                { field: 'level', op: '=', value: 'error' },
                { field: 'text', op: 'contains', value: 'npm' },
            ],
        ])
    })

    it('sends every value as a string, exit codes included', () => {
        const [[clause]] = ok('@exit_code:127')
        expect(clause).toEqual({ field: 'exit_code', op: '=', value: '127' })
        expect(typeof clause.value).toBe('string')
    })

    it('uses substring matching for command with : and exact with =', () => {
        expect(ok('@command:npm')[0][0].op).toBe('contains')
        expect(ok('-@command:npm')[0][0].op).toBe('not_contains')
        expect(ok('@command="npm test"')[0][0]).toEqual({ field: 'command', op: '=', value: 'npm test' })
        expect(ok('@session!=abc')[0][0].op).toBe('!=')
    })

    it('lower-cases keyword values and rejects unknown ones', () => {
        expect(ok('@stream:STDERR')[0][0].value).toBe('stderr')
        expect(err('@stream:stdin')).toMatch(/one of stdout, stderr, system or exit/)
    })

    it('explains mistakes', () => {
        expect(err('@strem:stderr')).toMatch(/Did you mean @stream/)
        expect(err('@stream')).toMatch(/needs an operator/)
        expect(err('@stream:')).toMatch(/needs a value/)
        expect(err('OR timeout')).toMatch(/both sides/)
        expect(err('timeout OR')).toMatch(/both sides/)
        expect(err('a OR OR b')).toMatch(/both sides/)
        expect(err('@exit_code:abc')).toMatch(/whole number/)
        expect(err('-@exit_code>0')).toMatch(/cannot negate/)
        expect(err('@stream>1')).toMatch(/takes : or !=/)
        expect(err('"open')).toMatch(/quote/)
        expect(err('-')).toMatch(/needs a term/)
    })

    it('keeps quoted operators as text', () => {
        expect(ok('"OR"')).toEqual([[{ field: 'text', op: 'contains', value: 'OR' }]])
    })

    it('enforces the gateway limits', () => {
        expect(err(Array.from({ length: 17 }, (_, i) => `t${i}`).join(' '))).toMatch(/at most 16 terms/)
        expect(err(Array.from({ length: 9 }, (_, i) => `t${i}`).join(' OR '))).toMatch(/at most 8/)
        expect(err(`"${'x'.repeat(513)}"`)).toMatch(/512 bytes/)
    })
})

describe('quick filter terms', () => {
    it('toggles a term in and out', () => {
        expect(toggleQueryTerm('', '@stream:stderr')).toBe('@stream:stderr')
        expect(toggleQueryTerm('npm', '@stream:stderr')).toBe('npm @stream:stderr')
        expect(toggleQueryTerm('npm @stream:stderr', '@stream:stderr')).toBe('npm')
        expect(toggleQueryTerm('a OR @stream:stderr', '@stream:stderr')).toBe('a')
        expect(hasQueryTerm('a @level:error', '@level:error')).toBe(true)
    })
})

describe('matchesSandboxLogFilter', () => {
    const block: MatchableBlock = {
        streams: ['system', 'stdout', 'stderr', 'exit'],
        source: 'exec',
        command: 'npm test',
        exitCode: 1,
        session: 'sess-1',
        level: 'error',
        lines: ['$ npm test', 'FAIL src/a.test.ts', 'exit_code=1 duration_ms=40'],
    }
    const event: MatchableBlock = {
        streams: ['system'], source: 'lifecycle', command: null, exitCode: null, session: null, level: 'info', lines: ['sandbox created'],
    }
    const match = (b: MatchableBlock, q: string) => matchesSandboxLogFilter(b, ok(q))

    it('matches the way the gateway does', () => {
        expect(match(block, '@exit_code>0')).toBe(true)
        expect(match(event, '@exit_code>0')).toBe(false)
        expect(match(block, 'fail @stream:stderr')).toBe(true)
        expect(match(block, '-@stream:stderr')).toBe(false)
        expect(match(event, '-@stream:stderr')).toBe(true)
        expect(match(event, '@command:npm OR created')).toBe(true)
        expect(match(block, '@command:NPM')).toBe(true)
        expect(match(block, '@level:error')).toBe(true)
        expect(match(event, '@level:error')).toBe(false)
    })
})
