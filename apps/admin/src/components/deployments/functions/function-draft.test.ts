import { describe, expect, it } from 'vitest'
import { ExecutionMode, type Function } from '@/server/functions'
import { draftFrom, draftProblem, draftToCreate, draftToUpdate, newDraft } from './function-draft'

function fn(partial: Partial<Function>): Function {
  return {
    id: 'fn-1',
    tenantId: 't',
    name: 'lookup_customer',
    description: 'Fetch a customer',
    mode: ExecutionMode.WEBHOOK,
    parameters: { type: 'object', properties: { email: { type: 'string' } }, required: ['email'] },
    timeoutMs: 0,
    memoryMb: 0,
    maxRetries: 3,
    enabled: true,
    ...partial,
  } as Function
}

describe('editing a stored function', () => {
  it('keeps stored header values unless a new one is typed, and never puts them in the draft value', () => {
    const f = fn({ webhook: { url: 'https://crm.example/api', method: 'GET', headers: { Authorization: 'Bearer secret-token-1234567890' }, timeoutMs: 8000 } as never })
    const draft = draftFrom(f)
    expect(draft.headers).toEqual([{ key: 'Authorization', stored: 'Bearer secret-token-1234567890', value: '' }])
    expect(draftToUpdate(draft, f)).toMatchObject({ webhook: { headers: { Authorization: 'Bearer secret-token-1234567890' } } })
    draft.headers[0].value = 'Bearer new'
    expect(draftToUpdate(draft, f)).toMatchObject({ webhook: { headers: { Authorization: 'Bearer new' } } })
  })

  it('reads the webhook timeout first and writes the one timeout to both places', () => {
    const f = fn({ webhook: { url: 'https://x.example', method: 'POST', headers: {}, timeoutMs: 8000 } as never, timeoutMs: 15000 })
    const draft = draftFrom(f)
    expect(draft.timeoutSec).toBe('8')
    draft.timeoutSec = '12'
    const update = draftToUpdate(draft, f)
    expect(update.timeoutMs).toBe(12000)
    expect(update.webhook?.timeoutMs).toBe(12000)
  })

  it('sends only name and description for a Wrap an API function, so mappings stay', () => {
    const f = fn({ mode: ExecutionMode.PROXY, proxy: { baseUrl: 'https://api.example', path: '/v1', method: 'GET', queryMapping: { q: 'query' } } as never })
    const draft = draftFrom(f)
    draft.description = 'New words'
    expect(draftToUpdate(draft, f)).toEqual({ id: 'fn-1', name: 'lookup_customer', description: 'New words' })
  })

  it('never sends max retries', () => {
    const f = fn({ webhook: { url: 'https://x.example', method: 'POST', headers: {}, timeoutMs: 0 } as never })
    expect('maxRetries' in draftToUpdate(draftFrom(f), f)).toBe(false)
    expect('maxRetries' in draftToCreate(draftFrom(f))).toBe(false)
  })

  it('sends a code function\'s network rule and memory', () => {
    const f = fn({
      mode: ExecutionMode.ISOLATED,
      isolated: { runtime: 'python', code: 'x', packages: ['pandas'], networkMode: 'whitelist', allowedHosts: ['api.example'] } as never,
      memoryMb: 256,
    })
    const draft = draftFrom(f)
    expect(draft.runtime).toBe('python3')
    expect(draftToUpdate(draft, f)).toMatchObject({
      memoryMb: 256,
      isolated: { runtime: 'python3', packages: ['pandas'], networkMode: 'whitelist', allowedHosts: ['api.example'] },
    })
    draft.network = 'deny'
    expect(draftToUpdate(draft, f).isolated?.allowedHosts).toEqual([])
  })

  it('keeps a schema rows cannot hold as JSON rather than dropping it', () => {
    const parameters = { type: 'object', properties: { a: { type: 'string', enum: ['x', 'y'] } } }
    const f = fn({ parameters, webhook: { url: 'https://x.example', method: 'POST', headers: {}, timeoutMs: 0 } as never })
    const draft = draftFrom(f)
    expect(draft.schemaText).not.toBeNull()
    expect(draftToUpdate(draft, f).parameters).toEqual(parameters)
  })
})

describe('creating', () => {
  it('defaults code functions to 512 MB and no internet', () => {
    const draft = { ...newDraft('code'), name: 'normalize', code: 'def handler(a): return a' }
    expect(draftProblem(draft)).toBeNull()
    expect(draftToCreate(draft)).toMatchObject({ memoryMb: 512, isolated: { networkMode: 'deny', allowedHosts: [] } })
  })

  it('says what is missing before saving', () => {
    expect(draftProblem(newDraft('url'))).toBe('Give the function a name.')
    expect(draftProblem({ ...newDraft('url'), name: 'x', url: 'crm' })).toMatch(/full URL/)
    expect(draftProblem({ ...newDraft('url'), name: 'x', url: 'https://a.example', headers: [{ key: 'X-Key', value: '' }] })).toMatch(/X-Key/)
    expect(draftProblem({ ...newDraft('code'), name: 'x', code: 'y', network: 'whitelist' })).toMatch(/hosts/)
    expect(draftProblem({ ...newDraft('url'), name: 'x', url: 'https://a.example', schemaText: '{' })).toMatch(/JSON/)
  })
})
