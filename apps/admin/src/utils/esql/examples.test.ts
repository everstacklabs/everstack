import { describe, expect, it } from 'vitest'
import { EDITOR_EXAMPLES, EDITOR_FIELDS } from './examples'
import { ESQL_FIELDS } from './fields'
import { esqlToSearchParams } from './to-search'

describe('query editor hints', () => {
    it.each(EDITOR_EXAMPLES.map((e) => e.q))('example %s compiles', (q) => {
        const r = esqlToSearchParams(q)
        expect(r.ok, r.ok ? undefined : (r.error ?? undefined)).toBe(true)
    })

    it.each(EDITOR_FIELDS)('field %s is known', (f) => {
        expect(ESQL_FIELDS.some((x) => x.id === f || (x.aliases ?? []).includes(f))).toBe(true)
    })

    it('reads the placeholder examples', () => {
        expect(esqlToSearchParams('status:error duration>2s').ok).toBe(true)
    })
})
