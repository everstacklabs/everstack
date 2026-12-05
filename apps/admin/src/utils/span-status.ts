/** Accept collector short names, OTLP enum names and canonical API statuses. */
export function canonicalSpanStatus(status?: string | null): 'OK' | 'ERROR' | 'UNSET' {
  switch (status?.trim().toUpperCase()) {
    case 'OK':
    case 'STATUS_CODE_OK':
    case 'SUCCESS': // Trace-level aggregate status from the API.
      return 'OK'
    case 'ERROR':
    case 'STATUS_CODE_ERROR':
      return 'ERROR'
    default:
      return 'UNSET'
  }
}

export function isSpanError(status?: string | null): boolean {
  return canonicalSpanStatus(status) === 'ERROR'
}

export function isSpanOk(status?: string | null): boolean {
  return canonicalSpanStatus(status) === 'OK'
}
