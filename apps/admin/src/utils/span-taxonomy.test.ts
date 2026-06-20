import { describe, it, expect } from 'vitest'
import {
  categoryFromObservationType,
  importanceForCategory,
  type SpanCategory,
} from './traces-common'
import {
  categoryIcons,
  categoryColors,
  categoryLabels,
  categoryTimelineColors,
} from './span-display-helpers'

describe('categoryFromObservationType', () => {
  it('maps semantic observation types to UI categories', () => {
    const cases: Record<string, SpanCategory> = {
      AGENT: 'agent',
      TOOL: 'tool',
      RETRIEVER: 'retriever',
      EMBEDDING: 'embedding',
      CACHE: 'cache',
      SANDBOX: 'sandbox',
      BROWSER: 'browser',
      COMPUTER: 'computer',
      GUARDRAIL: 'guardrail',
      SCORER: 'scorer',
      WORKFLOW: 'workflow',
      CHAIN: 'workflow',
      CONTROL: 'control',
      HTTP: 'http',
      INTEGRATION: 'integration',
      HARNESS: 'harness',
      MEDIA: 'media',
    }
    for (const [obsType, want] of Object.entries(cases)) {
      expect(categoryFromObservationType(obsType)).toBe(want)
      // case-insensitive
      expect(categoryFromObservationType(obsType.toLowerCase())).toBe(want)
    }
  })

  it('returns undefined for legacy/compat types so name-based mapping still runs', () => {
    for (const t of ['SPAN', 'EVENT', 'GENERATION', 'LLM', '', undefined]) {
      expect(categoryFromObservationType(t)).toBeUndefined()
    }
  })
})

describe('importanceForCategory', () => {
  it('treats execution roots as primary, the rest as secondary', () => {
    expect(importanceForCategory('agent')).toBe('primary')
    expect(importanceForCategory('workflow')).toBe('primary')
    expect(importanceForCategory('tool')).toBe('secondary')
    expect(importanceForCategory('sandbox')).toBe('secondary')
  })
})

describe('category style maps are exhaustive', () => {
  // Every category produced by categoryFromObservationType must have an entry in
  // each style map, or the tree/timeline render falls back to undefined.
  const semanticCategories: SpanCategory[] = [
    'agent', 'tool', 'retriever', 'embedding', 'sandbox', 'browser', 'computer',
    'guardrail', 'scorer', 'workflow', 'control', 'http', 'integration', 'harness', 'media',
  ]
  it('has icon, color, label, and timeline color for every semantic category', () => {
    for (const c of semanticCategories) {
      expect(categoryIcons[c], `icon for ${c}`).toBeDefined()
      expect(categoryColors[c], `color for ${c}`).toBeDefined()
      expect(categoryLabels[c], `label for ${c}`).toBeTruthy()
      expect(categoryTimelineColors[c], `timeline color for ${c}`).toBeDefined()
    }
  })
})
