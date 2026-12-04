import { describe, expect, it } from 'vitest'
import { categoryColors, categoryTimelineColors } from '@/utils/span-display-helpers'
import { BAR_TONE_CLASS, TONE_CLASS, kindStyle } from '@/utils/trace-kind-style'
import { finishMeaning, meaningHex, meaningTint, roleMeaning, tokenTint } from './trace-viz'

describe('trace colour key', () => {
    it('gives each chat role its meaning', () => {
        expect(roleMeaning('assistant')).toBe('model')
        expect(roleMeaning('user')).toBe('user')
        expect(roleMeaning('system')).toBe('tool')
        expect(roleMeaning('tool')).toBe('tool')
        expect(roleMeaning('Developer')).toBe('tool')
        expect(roleMeaning(undefined)).toBe('neutral')
    })

    it('reads a clean stop as ok and a cut-off reply as error', () => {
        for (const r of ['stop', 'end_turn', 'STOP', 'tool_calls', 'tool_use']) expect(finishMeaning(r)).toBe('ok')
        for (const r of ['length', 'max_tokens', 'MAX_TOKENS', 'content_filter', 'error']) expect(finishMeaning(r)).toBe('error')
        expect(finishMeaning('pause_turn')).toBe('neutral')
        expect(finishMeaning(undefined)).toBe('neutral')
    })

    it('routes the tree, bars, graph and gantt through one meaning per kind', () => {
        const llm = kindStyle('provider')
        const tool = kindStyle('tool')
        const retriever = kindStyle('retriever')
        expect([llm.tone, tool.tone, retriever.tone]).toEqual(['model', 'tool', 'data'])
        expect(TONE_CLASS.tool).toBe(meaningTint.tool.tile)
        expect(BAR_TONE_CLASS.model).toBe(meaningTint.model.bar)
        expect(categoryColors.tool.text).toBe(meaningTint.tool.text)
        expect(categoryColors.retriever.bg).toBe(meaningTint.data.soft)
        expect(categoryTimelineColors.provider).toEqual(meaningHex.model)
        expect(categoryTimelineColors.workflow).toEqual(meaningHex.neutral)
    })

    it('keeps green for "finished OK": checks are neutral', () => {
        expect(kindStyle('guardrail').tone).toBe('neutral')
        expect(kindStyle('scorer').tone).toBe('neutral')
    })

    it('colours tokens by meaning: input sky, output violet, cached teal', () => {
        expect(tokenTint.input).toBe(meaningTint.user)
        expect(tokenTint.output).toBe(meaningTint.model)
        expect(tokenTint.cached).toBe(meaningTint.data)
    })
})
