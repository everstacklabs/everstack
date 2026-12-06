import { describe, expect, it } from 'vitest'
import { categoryColors, categoryTimelineColors } from '@/utils/span-display-helpers'
import { BAR_TONE_CLASS, TONE_CLASS, kindStyle } from '@/utils/trace-kind-style'
import { finishMeaning, meaningHex, meaningTint, roleMeaning, timelineStatusColors, tokenTint } from './trace-viz'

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
        for (const mode of ['dark', 'light'] as const) {
            expect(categoryTimelineColors[mode].provider).toBe(meaningHex[mode].model)
            expect(categoryTimelineColors[mode].tool).toBe(meaningHex[mode].tool)
            expect(categoryTimelineColors[mode].workflow).toBe(meaningHex[mode].tool)
            expect(categoryTimelineColors[mode].gateway).toBe(meaningHex[mode].neutral)
        }
    })

    it('uses one error red for bars, and only errors draw an edge', () => {
        for (const mode of ['dark', 'light'] as const) {
            expect(timelineStatusColors[mode].ERROR).toBe(meaningHex[mode].error)
            expect(timelineStatusColors[mode].OK).toBe(meaningHex[mode].ok)
            const edged = (Object.keys(meaningHex[mode]) as (keyof (typeof meaningHex)['dark'])[]).filter(
                (m) => meaningHex[mode][m].border !== 'transparent',
            )
            expect(edged).toEqual(['error'])
            // Errors are opaque; healthy bars carry the tree's alpha (8-digit hex).
            expect(meaningHex[mode].error.fill).toMatch(/^#[0-9a-f]{6}$/)
            expect(meaningHex[mode].tool.fill).toMatch(/^#[0-9a-f]{8}$/)
        }
    })

    it('keeps green for "finished OK": checks are neutral', () => {
        expect(kindStyle('guardrail').tone).toBe('neutral')
        expect(kindStyle('scorer').tone).toBe('neutral')
    })

    it('colours tokens by meaning: input sky, output violet, cached teal', () => {
        expect(tokenTint.input).toBe(meaningTint.user)
        expect(tokenTint.output).toBe(meaningTint.model)
        expect(tokenTint.cached).toBe(meaningTint.data)
        // Audio output is model output: the model family, never teal (cached).
        expect(tokenTint.audio.text).toBe(meaningTint.model.text)
        expect(tokenTint.audio.bar).toContain('brand-secondary')
    })
})
