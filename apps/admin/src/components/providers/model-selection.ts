import type { ModelMetadata } from '@everstack/proto/everstack/providers/providers_pb'
import { matchesModel } from './catalog-search'

export type ModelOption = {
  id: string
  label: string
  metadata?: ModelMetadata
  custom?: boolean
}
export type ModelFilter = 'all' | 'selected' | 'new'

// Preserve selected IDs even if they are retired, are from YAML, or have not
// arrived from the custom-model query yet. Never drop them on an unrelated save.
export function modelOptions(
  catalog: ModelMetadata[],
  custom: { modelName: string; displayName: string }[],
  enabled: readonly string[],
): ModelOption[] {
  const saved = new Set(enabled)
  const byId = new Map<string, ModelOption>()
  for (const m of catalog) {
    if (m.name.trim().toLowerCase() === 'config' || (m.status === 'deprecated' && !saved.has(m.name))) continue
    byId.set(m.name, { id: m.name, label: m.displayName || m.name, metadata: m })
  }
  for (const m of custom) {
    if (m.modelName.trim().toLowerCase() !== 'config' && !byId.has(m.modelName))
      byId.set(m.modelName, { id: m.modelName, label: m.displayName || m.modelName, custom: true })
  }
  for (const id of saved) {
    if (!byId.has(id) && id.trim().toLowerCase() !== 'config') byId.set(id, { id, label: id })
  }
  return [...byId.values()].sort((a, b) => Number(saved.has(b.id)) - Number(saved.has(a.id)))
}

export function visibleModels(options: ModelOption[], query: string, filter: ModelFilter, selected: Set<string>) {
  return options.filter(
    (m) =>
      (filter !== 'new' || m.metadata?.freshness === 'new') &&
      (filter !== 'selected' || selected.has(m.id)) &&
      matchesModel(m.id, m.label, query),
  )
}

export function changeSelection(selected: Set<string>, ids: string[], enable: boolean) {
  const next = new Set(selected)
  for (const id of ids) {
    if (enable) next.add(id)
    else next.delete(id)
  }
  return next
}
