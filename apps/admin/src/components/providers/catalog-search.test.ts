import { expect, it } from 'vitest'
import { catalogMatches } from './catalog-search'

it('matches a provider-prefixed route and display label without surfacing retired models', () => {
  const astra = { name: 'openai/gpt-6.3-astra', displayName: 'GPT-6.3 Astra (OpenRouter)', status: 'stable' }
  const models = [astra, { ...astra, status: 'deprecated' }, { ...astra, name: 'config' }]
  for (const term of ['astra', 'GPT 6.3 Astra', 'gpt-6.3-astra', 'openai/gpt-6.3-astra']) {
    expect(catalogMatches(models, term)).toEqual([astra])
  }
  expect(catalogMatches(models, '6.2')).toEqual([])
  expect(catalogMatches(undefined, 'Astra')).toEqual([])
})
