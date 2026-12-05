import { describe, expect, it } from 'vitest'
import { formatRunDuration, parseWorkflowRunResult } from './workflow-run-result'

describe('parseWorkflowRunResult', () => {
  it('parses a completed run with nodes', () => {
    const result = parseWorkflowRunResult(
      JSON.stringify({
        run_id: 'r1',
        status: 'completed',
        output: 'done',
        error: '',
        duration_ms: 1520,
        nodes: [
          { id: 'n1', type: 'httpRequest', status: 'completed', duration_ms: 300, error: '', values: { a: '1' } },
          { id: 'n2', type: 'state', status: 'failed', duration_ms: 4, error: 'boom' },
        ],
      }),
    )
    expect(result).toEqual({
      runId: 'r1',
      status: 'completed',
      output: 'done',
      error: '',
      durationMs: 1520,
      message: '',
      nodes: [
        { id: 'n1', type: 'httpRequest', status: 'completed', durationMs: 300, error: '' },
        { id: 'n2', type: 'state', status: 'failed', durationMs: 4, error: 'boom' },
      ],
    })
  })

  it('keeps running status and the follow-up message', () => {
    const result = parseWorkflowRunResult(
      JSON.stringify({ run_id: 'r2', status: 'running', nodes: [], message: 'still running' }),
    )
    expect(result?.status).toBe('running')
    expect(result?.message).toBe('still running')
    expect(result?.nodes).toEqual([])
  })

  it('maps unknown statuses to failed and tolerates missing fields', () => {
    const result = parseWorkflowRunResult(JSON.stringify({ run_id: 'r3', status: 'cancelled' }))
    expect(result?.status).toBe('failed')
    expect(result?.durationMs).toBe(0)
    expect(result?.output).toBe('')
  })

  it('returns null for non-run results', () => {
    expect(parseWorkflowRunResult(undefined)).toBeNull()
    expect(parseWorkflowRunResult('Error: workflow not found')).toBeNull()
    expect(parseWorkflowRunResult(JSON.stringify({ workflow_id: 'w1' }))).toBeNull()
    expect(parseWorkflowRunResult('null')).toBeNull()
  })
})

describe('formatRunDuration', () => {
  it('formats durations', () => {
    expect(formatRunDuration(0)).toBe('-')
    expect(formatRunDuration(250)).toBe('250ms')
    expect(formatRunDuration(1520)).toBe('1.5s')
  })
})
