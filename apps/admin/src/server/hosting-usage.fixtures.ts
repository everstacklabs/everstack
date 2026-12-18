import type { ProjectUsage, UsageHome, UsageLine, UsageSnapshot, UsageSummary } from './hosting-usage'

// Deliberately synthetic amounts exercise rounding and withheld totals independently of any price book.
export const pricing: NonNullable<UsageSnapshot['pricing']> = { version: 1, sha256: 'a'.repeat(64), currency: 'USD', tentative: true, basis: 'sandbox' }
export const snapshot: UsageSnapshot = { month: '2026-12', started_at: '2026-12-01T00:00:00Z',
  as_of: '2026-12-16T12:00:00Z', closed: false, revision: 'b'.repeat(64), pricing, allowances: [] }
export const compute: UsageLine = { metric: 'compute', dimension: 'small', unit: 'copy_second',
  quantity: '1339200', quality: 'measured', usage_month: snapshot.month, estimate_micros: '3210000', pricing }
export const charge: UsageLine = { ...compute, metric: 'compute.sandbox_charge', unit: 'micros',
  quantity: '14765200', quality: 'estimated', estimate_micros: null }
export const summary: UsageSummary = { project_id: 'project1',
  gaps: ['database_unavailable','domain_unavailable','network_unavailable','preview_unavailable','public_http_unavailable','storage_unavailable'],
  totals: { metrics: [compute, charge], sandbox_charge_micros: '14765200', sandbox_quality: 'estimated',
    estimate_micros: '3210000', estimate_quality: 'estimated' } }
export const home: UsageHome = { ...snapshot, projects: [summary], projects_truncated: false }
export const service = { environment_id: 'env1', component_id: 'web', kind: 'app' as const }
export const project: ProjectUsage = { ...snapshot, ...summary, months: [snapshot.month],
  environments: [{ environment_id: 'env1', name: 'Production' }], components: [{ ...service, name: 'Web' }],
  rows: [compute, charge].map(line => ({ ...line, ...service })), next: null }
export const overview: ProjectUsage = { ...project, rows: [] }
export const uncovered: ProjectUsage = { ...project, started_at: null, as_of: null, pricing: null,
  months: [], gaps: [...project.gaps, 'prices_unavailable', 'unobserved'], rows: [],
  totals: { metrics: [], sandbox_charge_micros: null, sandbox_quality: 'unavailable',
    estimate_micros: null, estimate_quality: 'unavailable' } }
