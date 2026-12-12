import { describe, expect, it } from 'vitest'
import { getInitials, memberDate, memberDateISO } from './member-display'

describe('member display', () => {
  it('normalizes proto seconds and nanos, including bigint seconds', () => {
    expect(memberDateISO({ seconds: 1735689600n, nanos: 500000000 })).toBe('2025-01-01T00:00:00.500Z')
    expect(memberDateISO({ seconds: '1735689600' })).toBe('2025-01-01T00:00:00.000Z')
    expect(memberDateISO('2025-01-01T00:00:00Z')).toBe('2025-01-01T00:00:00.000Z')
  })
  it.each([undefined, null, '', 'invalid', {}, { seconds: 'invalid' }])('uses a placeholder for missing or malformed dates: %s', (value) => {
    expect(memberDate(value)).toBe('-')
  })
  it('uses the account initials for members too', () => {
    expect(getInitials('Preview Admin', 'admin@everstack.local')).toBe('PA')
    expect(getInitials('  Preview   Admin  ')).toBe('PA')
    expect(getInitials('', 'admin@everstack.local')).toBe('A')
    expect(getInitials()).toBe('U')
  })
})
