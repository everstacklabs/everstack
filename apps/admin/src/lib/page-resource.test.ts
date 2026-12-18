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
      expect(pageResource(path, true), path).not.toBe('unclassified')
      // The Deployments project list is a page only with the nav switch on.
      if (path !== '/deployments/projects') expect(pageResource(path), path).not.toBe('unclassified')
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
  it('moves only the Deployments entry and project list with the nav switch', () => {
    // Off: master's redirect to Studio.
    expect(pageResource('/deployments')).toBe('workflows')
    expect(pageResource('/deployments/projects')).toBe('unclassified')
    expect(pageResource('/deployments', true)).toBe('hosting')
    expect(pageResource('/deployments/projects', true)).toBe('hosting')
    for (const on of [false, true]) {
      expect(pageResource('/deployments/studio', on)).toBe('workflows')
      expect(pageResource('/deployments/projects/x', on)).toBe('unclassified')
      expect(pageResource('/deployments/sandboxes', on)).toBe('sandboxes')
      // The scoped project and thing pages read what the project page reads.
      expect(pageResource('/deployments/projects/shop/production', on)).toBe('sandboxes')
      expect(pageResource('/deployments/projects/shop/production/services/storefront/logs', on)).toBe('sandboxes')
      expect(pageResource('/deployments/unplaced/app/sb1', on)).toBe('sandboxes')
      expect(pageResource('/deployments/unplaced/app', on)).toBe('unclassified')
    }
  })
})
