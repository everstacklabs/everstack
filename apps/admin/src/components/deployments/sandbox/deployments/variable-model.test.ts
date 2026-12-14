import { expect, it } from 'vitest'
import type { AppVariableInput, AppVariables } from '@/server/sandbox-app'
import { suggestPort } from './release-model'
import { parseEnv, variablePlan, variableProblem, type VariableEdits } from './variable-model'

const literal = (name: string, value = 'example', secret = false): AppVariableInput => ({ name, value, secret })
const saved: AppVariables = {
  version: 'v1',
  variables: [
    { name: 'TOKEN', secret: true },
    { name: 'MODE', value: 'dev', secret: false },
  ],
}

it('sends the reviewed version even without edits, and never includes an untouched value', () => {
  expect(variablePlan({ version: '', variables: [] }, new Map()).patch).toBeUndefined()
  expect(variablePlan(saved, new Map()).patch).toEqual({ version: 'v1' })
  expect(variablePlan(saved, new Map([['MODE', literal('MODE', 'dev')]])).patch).toEqual({ version: 'v1' })
  const edits: VariableEdits = new Map()
  edits.set('TOKEN', null)
  edits.set('MODE', literal('MODE', 'dev', true))
  edits.set('NEW', literal('NEW', ''))
  const plan = variablePlan(saved, edits)
  expect(plan.count).toBe(3)
  expect(plan.patch).toEqual({ version: 'v1', set: [literal('MODE', 'dev', true), literal('NEW', '')], remove: ['TOKEN'] })
  expect(plan.rows.map((row) => row.state)).toEqual(['removed', 'updated', 'added'])
})

it('parses literal .env lines as secrets, preserving equals, quotes, comments inside quotes and references', () => {
  expect(parseEnv([
    ' # ignored', '', 'export TOKEN="a=b#c" # separate comment', " REGION = '  west  '",
    'URL=https://example.test/?a=b&c=d', 'REF=${TOKEN} # kept as written', 'LINES="a\\nb"', 'EMPTY=',
  ].join('\r\n'))).toEqual({ entries: [
    literal('TOKEN', 'a=b#c', true), literal('REGION', '  west  ', true), literal('URL', 'https://example.test/?a=b&c=d', true),
    literal('REF', '${TOKEN}', true), literal('LINES', 'a\nb', true), literal('EMPTY', '', true),
  ] })
})

it('preserves line breaks and indentation in quoted values and counts physical lines in errors', () => {
  const block = 'KEY="first\\\"line\n  # second\nlast" # ignored\nMODE=prod  '
  expect(parseEnv(block).entries).toEqual([literal('KEY', 'first"line\n  # second\nlast', true), literal('MODE', 'prod', true)])
  expect(parseEnv(block + '\nTOKEN=', saved).error).toMatch(/^Line 5\. Enter a new value/)
  expect(parseEnv("KEY='foo' trailing-text").entries).toBeUndefined()
})

it('rejects the whole paste on malformed, reserved, duplicate and NUL lines, without echoing input', () => {
  for (const bad of ['malformed', 'PORT=8081', 'EVS_API=1', '2KEY=1', 'OK=duplicate', 'TOKEN="unfinished', 'BAD=a\0b']) {
    const result = parseEnv('OK=must-stay-private\n' + bad)
    expect(result.entries).toBeUndefined()
    expect(result.error).toMatch(/^Line 2\./)
    expect(JSON.stringify(result)).not.toContain('must-stay-private')
    expect(result.error).not.toContain(bad)
  }
  expect(parseEnv('  # comment\n').error).toBeTruthy()
})

it('checks name syntax and UTF-8 byte limits, including names and separators in the total', () => {
  for (const name of ['', 'a.b', 'a-b', '123', 'A ', 'x'.repeat(129), 'PORT', 'EVS_']) {
    expect(variableProblem(literal(name))).toBeTruthy()
  }
  expect(variableProblem(literal('_' + 'a'.repeat(127)))).toBe('')
  expect(variableProblem(literal('port', '🌊'.repeat(4096)))).toBe('')
  expect(variableProblem(literal('KEY', '🌊'.repeat(4096) + 'b'))).toMatch(/16 KiB/)
  const edits: VariableEdits = new Map()
  for (const name of ['A', 'B', 'C', 'D']) edits.set(name, literal(name, 'a'.repeat(16381)))
  const empty = { version: '', variables: [] }
  expect(variablePlan(empty, edits).problem).toBe('')
  edits.set('D', literal('D', 'a'.repeat(16382)))
  expect(variablePlan(empty, edits).problem).toMatch(/64 KiB/)
  edits.clear()
  for (let n = 0; n < 63; n++) edits.set('X' + n, literal('X' + n))
  expect(variablePlan(saved, edits).problem).toMatch(/64 variables/)
  edits.set('TOKEN', null)
  expect(variablePlan(saved, edits).problem).toBe('')
})

it('avoids the current release, known listeners and the reserved port when suggesting a port', () => {
  expect(suggestPort(3000, [{ port: 3001 }, { port: 3002 }])).toBe('3003')
  expect(suggestPort(65535, Array.from({ length: 5080 }, (_, i) => ({ port: 3000 + i })))).toBe('8081')
})
