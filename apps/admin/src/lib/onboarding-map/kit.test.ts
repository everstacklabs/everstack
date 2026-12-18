import { describe, expect, it } from 'vitest'
import {
  DOCS_FOR_AGENTS,
  KEY_PLACEHOLDER,
  KIT_ORDER,
  SDKS,
  kitEnv,
  kitPartLive,
  kitPrompt,
  mcpCommand,
  mcpHeader,
  mcpUrl,
  oneLine,
} from './kit'

const BASE = 'https://acme.everstack.ai/'

describe('the kit', () => {
  it('builds the two variables, with a placeholder until a key is held', () => {
    expect(kitEnv(BASE, null)).toBe(
      `export EVERSTACK_API_KEY=${KEY_PLACEHOLDER}\nexport EVERSTACK_BASE_URL=https://acme.everstack.ai`,
    )
    expect(kitEnv(BASE, 'sk-test-123')).toContain('EVERSTACK_API_KEY=sk-test-123')
  })

  it('points MCP clients at /mcp and never puts the key in a command', () => {
    expect(mcpUrl(BASE)).toBe('https://acme.everstack.ai/mcp')
    const claude = oneLine(mcpCommand('claude', BASE) ?? '')
    expect(claude).toBe(
      'claude mcp add --transport http everstack https://acme.everstack.ai/mcp --header "Authorization: Bearer $EVERSTACK_API_KEY"',
    )
    const codex = oneLine(mcpCommand('codex', BASE) ?? '')
    expect(codex).toBe(
      'codex mcp add everstack --url https://acme.everstack.ai/mcp --bearer-token-env-var EVERSTACK_API_KEY',
    )
    expect(mcpCommand('other', BASE)).toBeNull()
    expect(mcpHeader(null)).toBe(`Authorization: Bearer ${KEY_PLACEHOLDER}`)
  })

  it('names the SDKs and the docs for agents', () => {
    expect(SDKS.python.install).toBe('pip install everstack')
    expect(SDKS.python.init).toContain('from everstack import Everstack')
    expect(SDKS.node.install).toBe('npm install @everstack/node')
    expect(DOCS_FOR_AGENTS).toBe('https://docs.everstack.ai/llms.txt')
  })

  it('marks a part live from its milestones', () => {
    expect(kitPartLive('route', new Set(['r1']))).toBe(false)
    expect(kitPartLive('route', new Set(['r2']))).toBe(true)
    expect(kitPartLive('sand', new Set(['s1']))).toBe(false)
    expect(kitPartLive('sand', new Set(['s1', 's2']))).toBe(true)
  })
})

describe('kitPrompt', () => {
  it('starts with everstack_setup and ends with everstack_check', () => {
    const prompt = kitPrompt(BASE, KIT_ORDER)
    const setup = prompt.indexOf('everstack_setup')
    const check = prompt.lastIndexOf('everstack_check')
    expect(setup).toBeGreaterThan(-1)
    expect(check).toBeGreaterThan(setup)
    for (const tool of ['sandbox_create', 'sandbox_exec', 'agent_create', 'run_agent', 'traces_recent']) {
      expect(prompt.indexOf(tool)).toBeGreaterThan(setup)
      expect(prompt.indexOf(tool)).toBeLessThan(check)
    }
    expect(prompt).toContain('https://acme.everstack.ai')
    expect(prompt).toContain(DOCS_FOR_AGENTS)
  })

  it('only asks for the chosen parts, numbered from 1', () => {
    const prompt = kitPrompt(BASE, ['sand'])
    expect(prompt).toContain('sandbox_create')
    expect(prompt).not.toContain('agent_create')
    expect(prompt).not.toContain('traces_recent')
    expect(prompt).toMatch(/^1\. /m)
    expect(prompt).not.toMatch(/^2\. /m)
  })

  it('never carries a key or a provider key', () => {
    const prompt = kitPrompt(BASE, KIT_ORDER)
    expect(prompt).not.toMatch(/sk-[a-z0-9]/i)
    expect(prompt).not.toContain(KEY_PLACEHOLDER)
  })

  it('has no long dashes', () => {
    expect(kitPrompt(BASE, KIT_ORDER)).not.toMatch(/[–—]/)
  })
})
