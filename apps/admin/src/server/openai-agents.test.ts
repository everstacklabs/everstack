import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  coalesceOpenAIHistory,
  eventText,
  openAIRequest,
  type OpenAIEvent,
} from './openai-agents'
import { setActiveOrgId } from '@/lib/active-org'

afterEach(() => {
  setActiveOrgId(null)
  vi.unstubAllGlobals()
})

it('scopes cookie-authenticated requests to the active organization', async () => {
  setActiveOrgId('org-active')
  const fetchMock = vi
    .fn()
    .mockResolvedValue(
      new Response('{}', {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    )
  vi.stubGlobal('fetch', fetchMock)
  await openAIRequest('/capabilities')
  expect(new Headers(fetchMock.mock.calls[0]![1].headers).get('x-org-id')).toBe(
    'org-active',
  )
})

describe('OpenAI session history recovery', () => {
  it('joins streamed fragments and replaces them with the saved message without hiding tool failures', () => {
    const event = (
      cursor: number,
      payload: Record<string, unknown>,
    ): OpenAIEvent => ({
      cursor,
      event_id: String(cursor),
      type: 'agent.session.output_text.delta',
      upstream_item_id: 'message-1',
      payload,
    })
    const fragments = [
      event(1, { delta: 'Hello ' }),
      event(2, { delta: 'world' }),
    ]
    expect(coalesceOpenAIHistory(fragments).map(eventText)).toEqual([
      'Hello world',
    ])
    const failure: OpenAIEvent = {
      cursor: 3,
      event_id: 'failed',
      type: 'everstack.tool.result',
      payload: {},
      tool_failed: true,
    }
    const recovered = {
      ...event(4, { content: [{ type: 'output_text', text: 'Hello world!' }] }),
      type: 'agent.session.item.recovered',
    }
    const history = coalesceOpenAIHistory([
      ...fragments,
      failure,
      recovered,
      event(5, { delta: '!' }),
    ])
    expect(history.map(eventText)).toEqual(['Hello world!', ''])
    expect(history[1]?.tool_failed).toBe(true)
    expect(history[0]?.cursor).toBe(1)
  })
})
