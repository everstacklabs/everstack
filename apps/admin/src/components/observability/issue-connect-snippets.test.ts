import { describe, expect, it } from 'vitest'
import { nodeSnippets, otelSnippets, pythonSnippets } from './issue-connect-snippets'

const BASE = 'https://gw.example.internal'
const all = (s: { code: string }[]) => s.map((x) => x.code).join('\n')

describe('Connect SDK snippets', () => {
  it('send to this console\'s gateway, not Cloud', () => {
    for (const code of [all(pythonSnippets(BASE)), all(nodeSnippets(BASE)), all(otelSnippets(BASE))]) {
      expect(code).toContain(BASE)
      expect(code).not.toContain('gateway.everstack.ai')
    }
    expect(all(pythonSnippets(BASE))).toContain(`base_url="${BASE}"`)
    expect(all(nodeSnippets(BASE))).toContain(`baseUrl: "${BASE}"`)
    expect(all(otelSnippets(BASE))).toContain(`${BASE}/api/public/otel/v1/traces`)
  })

  it('use issued key prefixes and await the Node capture', () => {
    expect(all(pythonSnippets(BASE))).toContain('sk-mf-')
    expect(all(nodeSnippets(BASE))).toContain('await client.captureException(')
  })

  it('import what they use', () => {
    expect(all(pythonSnippets(BASE))).toContain('from openai import OpenAI')
    expect(all(nodeSnippets(BASE))).toContain('import OpenAI from "openai"')
  })

  it('carry no hand-written OTLP curl', () => {
    expect(all(otelSnippets(BASE))).not.toContain('curl')
  })
})
