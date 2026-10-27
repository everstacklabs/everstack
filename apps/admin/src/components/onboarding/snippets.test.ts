import { describe, expect, it } from 'vitest'
import {
  AGENT_PLACEHOLDER,
  buildSnippets,
  KEY_PLACEHOLDER,
  MODEL_PLACEHOLDER,
  SNIPPET_TABS,
} from './snippets'

const BASE = 'https://acme.eu-gra-1.everstack.ai'

describe('buildSnippets (gateway path)', () => {
  const snippets = buildSnippets({
    path: 'gateway',
    base: BASE,
    model: '@anthropic/claude-haiku-4-5',
  })

  it('authenticates every language with a Bearer token, never x-evs-api-key', () => {
    for (const tab of SNIPPET_TABS) {
      const code = snippets[tab.value]
      expect(code).not.toContain('x-evs-api-key')
      expect(code).toContain(KEY_PLACEHOLDER)
    }
    expect(snippets.curl).toContain(`Authorization: Bearer ${KEY_PLACEHOLDER}`)
  })

  it('points the OpenAI SDKs at this instance /v1 with the routable model', () => {
    expect(snippets.python).toContain('from openai import OpenAI')
    expect(snippets.python).toContain(`base_url="${BASE}/v1"`)
    expect(snippets.node).toContain('import OpenAI from "openai"')
    expect(snippets.node).toContain(`baseURL: "${BASE}/v1"`)
    expect(snippets.go).toContain(`option.WithBaseURL("${BASE}/v1")`)
    for (const tab of SNIPPET_TABS) {
      expect(snippets[tab.value]).toContain('@anthropic/claude-haiku-4-5')
    }
  })

  it('keeps every line short enough for the panel', () => {
    for (const tab of SNIPPET_TABS) {
      for (const line of snippets[tab.value].split('\n')) {
        expect(line.length, `${tab.value}: ${line}`).toBeLessThanOrEqual(72)
      }
    }
  })

  it('inlines the real key only when one is passed', () => {
    const withKey = buildSnippets({
      path: 'gateway',
      base: BASE,
      model: '@openai/gpt-5.4-mini',
      apiKey: 'sk-evs-secret',
    })
    expect(withKey.curl).toContain('Bearer sk-evs-secret')
    expect(withKey.curl).not.toContain(KEY_PLACEHOLDER)
  })

  it('falls back to a model placeholder when nothing is routable', () => {
    const none = buildSnippets({ path: 'gateway', base: BASE, model: null })
    expect(none.curl).toContain(`"model": "${MODEL_PLACEHOLDER}"`)
  })
})

describe('buildSnippets (agent path)', () => {
  it('invokes the deployed agent with a Bearer token', () => {
    const snippets = buildSnippets({
      path: 'agent',
      base: BASE,
      model: '@openai/gpt-5.4-mini',
      agentId: 'agent-42',
    })
    expect(snippets.curl).toContain(`${BASE}/v1/deploy/agent-42/invoke`)
    expect(snippets.curl).toContain(`Authorization: Bearer ${KEY_PLACEHOLDER}`)
    expect(snippets.node).toContain('agentId: "agent-42"')
  })

  it('uses an agent placeholder before the agent exists', () => {
    const snippets = buildSnippets({ path: 'agent', base: BASE, model: null })
    expect(snippets.curl).toContain(AGENT_PLACEHOLDER)
  })
})
