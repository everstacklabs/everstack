import { expect, it } from 'vitest'
import type { ModelMetadata } from '@everstack/proto/everstack/providers/providers_pb'
import { changeSelection, modelOptions, visibleModels } from './model-selection'

const model = (name: string, status = 'stable', freshness = '') =>
  ({ name, displayName: name, status, freshness }) as ModelMetadata

it('keeps stored selections and merges custom models without offering retired or synthetic ones', () => {
  const options = modelOptions(
    [
      model('config'),
      model('saved', 'deprecated'),
      model('old', 'deprecated'),
      model('gpt-6.3-astra', 'stable', 'new'),
    ],
    [
      { modelName: 'saved', displayName: 'Duplicate' },
      { modelName: 'custom', displayName: 'Local' },
    ],
    ['missing', 'saved'],
  )
  expect(options.map((m) => m.id)).toEqual(['saved', 'missing', 'gpt-6.3-astra', 'custom'])
  expect(options[0].metadata?.status).toBe('deprecated')
  expect(visibleModels(options, '', 'new', new Set()).map((m) => m.id)).toEqual(['gpt-6.3-astra'])
  expect(visibleModels(options, 'local', 'all', new Set()).map((m) => m.id)).toEqual(['custom'])
})

it('applies bulk changes only to visible models, preserving hidden choices and the original draft', () => {
  const before = new Set(['saved', 'hidden'])
  const options = modelOptions([model('gpt-6.3-astra'), model('gpt-6.2-astra')], [], [...before])
  const ids = visibleModels(options, 'GPT 6.3 Astra', 'all', before).map((m) => m.id)
  const after = changeSelection(before, ids, true)
  expect(Array.from(after)).toEqual(['saved', 'hidden', 'gpt-6.3-astra'])
  expect(changeSelection(after, ids, false)).toEqual(before)
  expect(visibleModels(options, 'astra', 'selected', before)).toEqual([])
})
