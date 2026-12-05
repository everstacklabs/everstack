/**
 * Saves what the Metrics page has loaded as a file, CSV or JSON. The page's
 * overflow menu offers it.
 */
export function downloadMetricsExport(payload: unknown, format: 'json' | 'csv') {
  const name = `metrics-board-${new Date().toISOString().replace(/[:.]/g, '-')}`
  const content =
    format === 'json'
      ? // int64 proto fields are bigint, which JSON.stringify rejects.
        JSON.stringify(payload, (_key, value: unknown) => (typeof value === 'bigint' ? value.toString() : value), 2)
      : toCsv(payload)
  const blob = new Blob([content], { type: format === 'json' ? 'application/json' : 'text/csv' })
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = `${name}.${format}`
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
}

function toCsv(payload: unknown): string {
  const rows: string[] = [['section', 'key', 'value'].join(',')]
  const flat = flatten(payload)
  for (const [key, value] of Object.entries(flat)) {
    rows.push(['metrics', csvEscape(key), csvEscape(String(value))].join(','))
  }
  return rows.join('\n')
}

function flatten(value: unknown, prefix = ''): Record<string, unknown> {
  if (value === null || value === undefined) return { [prefix]: '' }
  if (typeof value !== 'object') return { [prefix]: value }
  if (Array.isArray(value)) {
    return value.reduce<Record<string, unknown>>((acc, item, index) => {
      Object.assign(acc, flatten(item, `${prefix}[${index}]`))
      return acc
    }, {})
  }
  return Object.entries(value as Record<string, unknown>).reduce<
    Record<string, unknown>
  >((acc, [key, item]) => {
    Object.assign(acc, flatten(item, prefix ? `${prefix}.${key}` : key))
    return acc
  }, {})
}

function csvEscape(value: string): string {
  if (!/[",\n]/.test(value)) return value
  return `"${value.replace(/"/g, '""')}"`
}
