import { describe, expect, it } from 'vitest'
import { SNIPPET_COLUMNS, nodeSnippets, otelSnippets, pythonSnippets } from './issue-connect-snippets'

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

  it('fit the sheet: no line is cut, and the base URL sits on a line of its own', () => {
    // A long self-hosted URL must not push anything else off the edge.
    const long = 'https://everstack-gateway.platform.internal.example.com:8443'
    for (const snippets of [pythonSnippets(long), nodeSnippets(long)]) {
      for (const line of all(snippets).split('\n')) {
        if (line.includes(long)) expect(line.trim()).toMatch(/^(base_url=|baseUrl: )"[^"]+",$/)
        else expect(line.length, line).toBeLessThanOrEqual(SNIPPET_COLUMNS)
      }
    }
  })

  it('number the steps: install, create the client, capture errors', () => {
    const titles = (s: { title?: string }[]) => s.map((x) => x.title).filter(Boolean)
    expect(titles(pythonSnippets(BASE))).toEqual(['Install', 'Create the client', 'Capture errors'])
    expect(titles(nodeSnippets(BASE))).toEqual(['Install', 'Create the client', 'Capture errors'])
    expect(titles(otelSnippets(BASE))).toEqual(['Point your exporter here'])
    // The first snippet always opens a step.
    for (const s of [pythonSnippets(BASE), nodeSnippets(BASE), otelSnippets(BASE)]) expect(s[0]?.title).toBeTruthy()
  })

  it('use a current example model', () => {
    for (const code of [all(pythonSnippets(BASE)), all(nodeSnippets(BASE))]) {
      expect(code).toContain('gpt-5.5')
      expect(code).not.toContain('gpt-4o')
    }
  })
})
