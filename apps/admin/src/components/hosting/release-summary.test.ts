import { expect, it } from 'vitest'
import type { AppStatus } from '@/server/sandbox-app'
import { customDomain, excerpt, releaseSummary } from './release-summary'

const release = {
  id: 'active', state: 'live', kind: 'github', port: 4000, created_at: '2026-05-06T12:00:00Z',
  repo: 'https://github.com/team/project.git', ref: 'main', commit_author: 'Lin',
  commit_message: 'Review change\nDetails', start: 'private', build: 'private', detail: 'private',
} as const
const status: AppStatus = { active_release: 'active', published: true, revision: 3, keep_running: true, history: [release] }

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

it('omits unsafe and missing release metadata', () => {
  const summary = releaseSummary({ ...status, history: [{
    ...release, ref: 'API_KEY=private', repo: 'https://private@host/team/project',
    commit_message: 'use postgres://private@host/db', commit_author: 'Bearer private', created_at: 'invalid',
  }] })
  expect(summary).toEqual({ source: 'GitHub', linkable: true })
  expect(JSON.stringify(summary)).not.toContain('private')
})


it('treats a domain as a hostname, never an address with credentials, ports or paths', () => {
  expect(customDomain('Example.TEST')).toBe('example.test')
  for (const value of ['https://example.test', 'user@host.test', 'test:443', '..', 'test/path', 'x?a=b', 'a.<b>', 'a.-b', undefined]) {
    expect(customDomain(value)).toBeUndefined()
  }
})
