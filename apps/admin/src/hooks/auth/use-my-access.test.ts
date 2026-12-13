import { describe, expect, it } from 'vitest'
import { canViewPath } from './use-my-access'

describe('canViewPath', () => {
  it('checks evaluation creation and detail without granting access to separate libraries', () => {
    const viewer = { enforced: true, permissions: ['evals.view'] }
    const reviewer = { enforced: true, permissions: ['annotations.view'] }
    for (const path of ['/evaluations', '/evaluations/new', '/evaluations/old-schedule', '/evaluations/158614d5-e447-4561-a326-a673969ea321', '/evaluations/runs/compare']) {
      expect(canViewPath(viewer, path), path).toBe(true)
      expect(canViewPath(reviewer, path), path).toBe(false)
    }
    for (const path of ['/evaluations/datasets/abc', '/evaluations/prompts-library/prompt', '/evaluations/annotation-queues/queue/annotate', '/evaluations/playground']) {
      expect(canViewPath(viewer, path), path).toBe(false)
    }
    expect(canViewPath(reviewer, '/evaluations/annotation-queues/queue/annotate')).toBe(true)
  })

  it('shows every page while loading or when the instance does not enforce', () => {
    expect(canViewPath(undefined, '/gateway/mcp')).toBe(true)
    expect(canViewPath({ enforced: false, permissions: [] }, '/gateway/mcp')).toBe(true)
  })

  it('hides a page only when enforced and the role lacks its view permission', () => {
    const access = { enforced: true, permissions: ['mcp.view'] }
    expect(canViewPath(access, '/gateway/mcp')).toBe(true)
    expect(canViewPath(access, '/vault/api-keys')).toBe(false)
  })

  it('never hides pages about the signed-in person or unclassified pages', () => {
    const access = { enforced: true, permissions: [] }
    expect(canViewPath(access, '/')).toBe(true)
    expect(canViewPath(access, '/account/profile')).toBe(true)
    expect(canViewPath(access, '/somewhere/new')).toBe(true)
  })
})
