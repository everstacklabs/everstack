import { expect, it } from 'vitest'
import { appSearch, databaseSearch, productionSearch, resourceId } from './hosting-search'

const id = '12345678-abcd-4111-8111-aaaaaaaaaaaa'

it.each(['logs', 'load', 'variables', 'domains', 'settings', 'releases', 'shell'])('restores the %s tab from the URL', (tab) => {
  expect(appSearch.parse({ tab })).toEqual({ tab })
})

it('accepts only one database choice on the variables tab and discards unrelated input', () => {
  expect(appSearch.parse({ tab: 'variables', database: id.toUpperCase() })).toEqual({ tab: 'variables', database: id })
  expect(appSearch.parse({ tab: 'variables', disconnect: id })).toEqual({ tab: 'variables', disconnect: id })
  expect(appSearch.parse({ tab: 'variables', database: id, disconnect: id })).toEqual({ tab: 'variables' })
  expect(appSearch.parse({ tab: 'variables', database: 'https://example.com', value: 'secret' })).toEqual({ tab: 'variables' })
  expect(appSearch.parse({ tab: 'logs', database: id })).toEqual({ tab: 'logs' })
  expect(appSearch.parse({ tab: 'invalid', disconnect: id })).toEqual({})
  expect(databaseSearch.parse({ tab: 'settings' })).toEqual({ tab: 'settings' })
  expect(databaseSearch.parse({ tab: 'connect' })).toEqual({ tab: 'connect' })
  expect(databaseSearch.parse({ tab: 'query', sql: 'anything' })).toEqual({})
})

it('limits project sandbox routing to a single opaque identifier and known tab', () => {
  expect(productionSearch.parse({ sandbox: 'dev-box', tab: 'settings' })).toEqual({ sandbox: 'dev-box', tab: 'settings' })
  expect(productionSearch.parse({ sandbox: 'app/../prod', tab: 'query', command: 'whoami' })).toEqual({})
})

it('rejects a partial or encoded path and accepts opaque identifiers', () => {
  for (const key of ['', '.', '..', '%2e%2e', 'a/b', 'a?b', 'a#b', ' id', 'a'.repeat(257)]) expect(resourceId(key)).toBe(false)
  for (const key of ['sbx-abc_0', '14', id]) expect(resourceId(key)).toBe(true)
})

it('keeps one selection and exposes only Files and Settings for project services', () => {
  expect(productionSearch.parse({ service: id, tab: 'files', key: 'private' })).toEqual({ service: id, tab: 'files' })
  expect(productionSearch.parse({ service: id, tab: 'settings' })).toEqual({ service: id, tab: 'settings' })
  expect(productionSearch.parse({ service: id, tab: 'shell' })).toEqual({ service: id })
  expect(productionSearch.parse({ service: id, sandbox: 'dev-box', tab: 'settings' })).toEqual({})
  expect(productionSearch.parse({ service: 'a/b', tab: 'settings' })).toEqual({})
  expect(productionSearch.parse({ sandbox: 'dev-box', tab: 'files' })).toEqual({ sandbox: 'dev-box' })
})
