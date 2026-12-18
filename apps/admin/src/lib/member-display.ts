/** Auth APIs return proto timestamps; normalize them before displaying dates. */
export function memberDateISO(value: unknown): string {
  if (value == null || value === '') return ''
  let date: Date
  if (typeof value === 'object' && 'seconds' in value) {
    const timestamp = value as { seconds: bigint | number | string; nanos?: number }
    date = new Date(Number(timestamp.seconds) * 1000 + (timestamp.nanos ?? 0) / 1_000_000)
  } else if (typeof value === 'string' || typeof value === 'number') {
    date = new Date(value)
  } else return ''
  return Number.isFinite(date.getTime()) ? date.toISOString() : ''
}

export function memberDate(value: unknown): string {
  const iso = memberDateISO(value)
  return iso ? new Date(iso).toLocaleDateString() : '-'
}

/** Shared with the account menu so a member has the same avatar everywhere. */
export function getInitials(name?: string, email?: string): string {
  const parts = name?.trim().split(/\s+/).filter(Boolean)
  if (parts?.length) return parts.map((part) => part[0]).join('').toUpperCase().slice(0, 2)
  return email?.[0]?.toUpperCase() || 'U'
}
