import { describe, expect, it } from 'vitest'
import { pageResource } from './page-resource'
import { isPublicAuthRoute } from './auth-routes'
import routes from '../routeTree.gen.ts?raw'

describe('instance pages', () => {
  it('classifies every production dashboard route', () => {
    const manifest = routes.split('export interface FileRoutesByFullPath {')[1].split('}')[0]
    const checked = new Set<string>()
    for (const match of manifest.matchAll(/^  '([^']+)': typeof /gm)) {
      const path = match[1]
      if (isPublicAuthRoute(path) || path === '/demo/tanstack-query') continue
      expect(pageResource(path), path).not.toBe('unclassified')
      checked.add(path)
    }
    expect(checked.size).toBeGreaterThan(60)
  })
  it('keeps access to the shell and classifies nested pages', () => {
    expect(pageResource('/')).toBeNull()
    expect(pageResource('/deployments/sandboxes/abc/network')).toBe('sandboxes')
    expect(pageResource('/settings/members')).toBe('members')
    expect(pageResource('/deployments/new-resource')).toBe('unclassified')
  })
})
