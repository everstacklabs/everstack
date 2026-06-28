import { describe, it, expect } from 'vitest'
import { getSpanDisplayName } from './span-title-name-map'

describe('getSpanDisplayName — semantic taxonomy names', () => {
  it('renders readable titles for the M1 emitter span names', () => {
    const cases: Record<string, string> = {
      'sandbox.fs.write': 'Sandbox FS: Write',
      'sandbox.exec.git': 'Sandbox Exec: git',
      'browser.navigate': 'Browser: Navigate',
      'memory.retrieve': 'Memory Retrieve',
      'workflow.run': 'Workflow Run',
      'workflow.node.provider': 'Workflow Node: Provider',
      'mcp.tool.call': 'MCP Tool Call',
      'a2a.call': 'A2A Call',
      'scorer.pipeline': 'Scorer Pipeline',
      'scorer.task_completion': 'Scorer: Task Completion',
      'vector.query': 'Vector Query',
      'embedding.embed': 'Embedding',
      'harness.run': 'Harness Run',
      'integration.github': 'Integration: Github',
    }
    for (const [name, want] of Object.entries(cases)) {
      expect(getSpanDisplayName(name), name).toBe(want)
    }
  })

  it('still maps the legacy gateway/provider names', () => {
    expect(getSpanDisplayName('gateway.chat.completion')).toBe('Chat Completion')
    expect(getSpanDisplayName('provider.openai.chat')).toBe('OpenAI API Call')
  })
})
