import { expect, it } from 'vitest'
import type { AppStatus } from '@/server/sandbox-app'
import { customDomain, excerpt, releaseSummary } from './release-summary'

const release = {
  id: 'active', state: 'live', kind: 'github', port: 4000, created_at: '2026-05-06T12:00:00Z',
  repo: 'https://github.com/team/project.git', ref: 'main', commit_author: 'Lin',
  commit_message: 'Review change\nDetails', start: 'private', build: 'private', detail: 'private',
} as const
const status: AppStatus = { active_release: 'active', published: true, revision: 3, keep_running: true, history: [release] }
const pemMarker = (boundary: 'BEGIN' | 'END', type = 'PRIVATE KEY') => `-----${boundary} ${type}-----`
const jwt = ['{"alg":"HS256"}', '{"sub":"123"}', 'test signature'].map((part) => btoa(part).replace(/=+$/, '')).join('.')

it('summarizes just the latest release and checks the active release for linking', () => {
  expect(releaseSummary(status)).toEqual({
    title: 'Review change', repo: 'team/project', ref: 'main', author: 'Lin',
    when: release.created_at, source: 'GitHub', linkable: true,
  })
  expect(releaseSummary({ ...status, history: [
    { ...release, id: 'new', state: 'failed', commit_message: 'Fix the title' },
    { ...release, kind: 'running_port' },
  ] })).toMatchObject({ title: 'Fix the title', linkable: false })
  expect(releaseSummary({ ...status, history: [] })).toBeUndefined()
})

it('keeps the commit, author, long repository and branch together', () => {
  const repo = 'everstacklabs/customer-portal-frontend'
  const ref = 'feature/add-international-delivery-times'
  const title = 'Refresh the session token on expiry'
  const author = 'Jay Cookie <jay@example.test>'
  expect(releaseSummary({ ...status, history: [{
    ...release, repo, ref, commit_message: title + '\nDetails', commit_author: author,
  }] })).toMatchObject({ repo, ref, title, author })
})

it('validates GitHub names and refs independently of the rest of the release', () => {
  const summary = releaseSummary({ ...status, history: [{
    ...release, ref: 'API_KEY=private', repo: 'https://private@host/team/project',
    commit_message: 'Fix password reset email', commit_author: 'Lin', created_at: 'invalid',
  }] })
  expect(summary).toEqual({ source: 'GitHub', linkable: true, title: 'Fix password reset email', author: 'Lin' })
  expect(JSON.stringify(summary)).not.toContain('private')
  for (const repo of ['//team/project', '../project', 'owner/-repo', 'owner/project?key=value', 'owner/sub/project']) {
    expect(releaseSummary({ ...status, history: [{ ...release, repo }] })?.repo).toBeUndefined()
  }
  for (const ref of ['../main', 'feature/../main', 'bad//ref', 'main\nsecond', 'user:pass', 'main?token=value', 'two words']) {
    expect(releaseSummary({ ...status, history: [{ ...release, ref }] })?.ref).toBeUndefined()
  }
  for (const ref of ['HEAD', '']) {
    expect(releaseSummary({ ...status, history: [{ ...release, ref }] })?.ref).toBe('Default branch')
  }
  for (const ref of ['feature/token-refresh', 'a'.repeat(40), 'release/' + 'b'.repeat(100)]) {
    expect(releaseSummary({ ...status, history: [{ ...release, ref }] })?.ref).toBe(ref)
  }
})

it.each([
  'Fix password reset email', 'Refresh the session token on expiry', 'Add sign in with cookie banner',
  'feature/add-international-delivery-times', 'everstacklabs/customer-portal-frontend',
  'level=info msg="order sent"', '{"level":"info","msg":"ok"}', 'GET https://example.com/orders 200',
  'Basic authentication guide', 'Document the secret key rotation', 'task-internationalization',
  'token=[REDACTED] status=ok', 'Authorization: Bearer [REDACTED]', '{"password":"[REDACTED]"}',
  'Refresh token: handle retries', 'a'.repeat(50),
])('keeps ordinary text intact: %s', (text) => {
  expect(excerpt(text)).toBe(text)
})

it.each([
  'sk-proj-' + 'a'.repeat(24), 'sk-' + 'b'.repeat(32), 'ghp_' + 'c'.repeat(36),
  'github_pat_' + 'd'.repeat(22) + '_' + 'e'.repeat(59), 'AKIA' + 'Z'.repeat(16),
  jwt, pemMarker('BEGIN', 'RSA PRIVATE KEY'),
])('masks only the credential in a sentence', (credential) => {
  expect(excerpt('Rotate ' + credential + ' before deploy')).toBe('Rotate [redacted] before deploy')
})

it.each([
  ['Fetch https://kim:private@example.test/orders now', 'Fetch https://kim:[redacted]@example.test/orders now'],
  ['Check postgres://private@host/db first', 'Check postgres://[redacted]@host/db first'],
  ['Authorization: Bearer private rejected', 'Authorization: Bearer [redacted] rejected'],
  ['GET /orders?token=private&page=2', 'GET /orders?token=[redacted]&page=2'],
  ['level=warn TOKEN=private retry=true', 'level=warn TOKEN=[redacted] retry=true'],
  ['{"clientSecret":"private","msg":"ok"}', '{"clientSecret":"[redacted]","msg":"ok"}'],
  ['password="several words" status=ok', 'password="[redacted]" status=ok'],
  [`Check ${pemMarker('BEGIN')}abc${pemMarker('END')} now`, 'Check [redacted] now'],
])('preserves the rest of a structured value', (text, masked) => {
  expect(excerpt(text)).toBe(masked)
})

it('limits the first line after masking, even when a credential crosses the limit', () => {
  expect(excerpt('subject\r\nmore')).toBe('subject')
  expect(excerpt('a'.repeat(200))).toBe('a'.repeat(160))
  const prefix = 'x'.repeat(143) + ' '
  expect(excerpt(prefix + 'ghp_' + 'b'.repeat(36))).toBe(prefix + '[redacted]')
})

it.each(['\u001b[31msecret', 'abc\u202edef', 'abc\u2066def', 'abc\u0000def', '', null])('rejects controls, bidi overrides and missing lines', (text) => {
  expect(excerpt(text)).toBeUndefined()
})

it('treats a domain as a hostname, never an address with credentials, ports or paths', () => {
  expect(customDomain('Example.TEST')).toBe('example.test')
  for (const value of ['https://example.test', 'user@host.test', 'test:443', '..', 'test/path', 'x?a=b', 'a.<b>', 'a.-b', undefined]) {
    expect(customDomain(value)).toBeUndefined()
  }
})
