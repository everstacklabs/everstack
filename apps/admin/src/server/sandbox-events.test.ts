import { afterEach, describe, expect, it, vi } from 'vitest'
import { listSandboxEvents } from './sandbox'

afterEach(() => vi.unstubAllGlobals())

describe('listSandboxEvents', () => {
    it('reads the all-time count from the proto field `total`', async () => {
        vi.stubGlobal('fetch', vi.fn().mockResolvedValue(new Response(
            JSON.stringify({ events: [{ id: '1', eventType: 'ready', createdAt: '2026-12-05T10:00:00Z' }], total: 142 }),
            { status: 200, headers: { 'Content-Type': 'application/json' } },
        )))
        const res = await listSandboxEvents('t1', 'sbx_1', { limit: 200 })
        expect(res.totalCount).toBe(142)
        expect(res.events).toHaveLength(1)
    })
})
