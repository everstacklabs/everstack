import { describe, expect, it } from 'vitest'
import { canonicalSpanStatus, isSpanError, isSpanOk } from './span-status'

describe('span statuses from every ingestion path', () => {
  it.each(['ok', 'Ok', 'OK', 'status_code_ok', 'STATUS_CODE_OK', ' Status_Code_Ok '])('recognises success: %s', (status) => {
    expect(canonicalSpanStatus(status)).toBe('OK')
    expect(isSpanOk(status)).toBe(true)
    expect(isSpanError(status)).toBe(false)
  })
  it.each(['error', 'Error', 'ERROR', 'status_code_error', 'STATUS_CODE_ERROR', ' Status_Code_Error '])('recognises error: %s', (status) => {
    expect(canonicalSpanStatus(status)).toBe('ERROR')
    expect(isSpanError(status)).toBe(true)
    expect(isSpanOk(status)).toBe(false)
  })
  it.each(['unset', 'Unset', 'UNSET', 'STATUS_CODE_UNSET', '', undefined, null, 'unknown'])('keeps absent status neutral: %s', (status) => {
    expect(canonicalSpanStatus(status)).toBe('UNSET')
    expect(isSpanError(status)).toBe(false)
    expect(isSpanOk(status)).toBe(false)
  })
  it('accepts the trace-level success aggregate', () => {
    expect(isSpanOk('success')).toBe(true)
  })
})
