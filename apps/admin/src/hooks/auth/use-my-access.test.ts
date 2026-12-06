import { describe, expect, it } from 'vitest'
import { canViewPath } from './use-my-access'

describe('canViewPath', () => {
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
