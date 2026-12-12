type Model = { name: string; displayName: string; status: string }

// Treat API identifiers and display labels alike, including "GPT 6.3 Astra".
function normalized(text: string) {
  return text
    .trim()
    .toLowerCase()
    .replace(/[\s_./-]+/g, ' ')
}

export function matchesModel(name: string, label: string, query: string) {
  const term = normalized(query)
  return !term || normalized(name).includes(term) || normalized(label).includes(term)
}

export function catalogMatches(models: readonly Model[] = [], query = '') {
  return models.filter(
    (model) =>
      model.name.trim().toLowerCase() !== 'config' &&
      model.status !== 'deprecated' &&
      matchesModel(model.name, model.displayName, query),
  )
}
