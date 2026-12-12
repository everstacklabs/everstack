import { describe, expect, it } from 'vitest'
import { passageEstimate, readKnowledgeFiles } from './knowledge-files'

describe('readKnowledgeFiles', () => {
    it('turns each .txt and .md file into one document named after the file', async () => {
        const out = await readKnowledgeFiles([
            new File(['Starter is $29 a month.\n'], 'plans.md'),
            new File(['Refunds within 30 days'], 'refunds.TXT'),
        ])
        expect(out.documents).toEqual([
            { source: 'plans.md', content: 'Starter is $29 a month.' },
            { source: 'refunds.TXT', content: 'Refunds within 30 days' },
        ])
        expect(out.refused).toEqual([])
    })

    it('turns away other files and empty ones, saying why', async () => {
        const out = await readKnowledgeFiles([new File(['%PDF'], 'deck.pdf'), new File(['  \n'], 'blank.md')])
        expect(out.documents).toEqual([])
        expect(out.refused).toEqual(['deck.pdf is not a .txt or .md file', 'blank.md is empty'])
    })
})

describe('passageEstimate', () => {
    it('rounds up to whole passages', () => {
        expect(passageEstimate('', 512)).toBe(0)
        expect(passageEstimate('x'.repeat(390), 512)).toBe(1)
        expect(passageEstimate('x'.repeat(1025), 512)).toBe(3)
    })
})
