import { describe, expect, it } from 'vitest'
import { summarizeApprovalToolCall } from './inline-approval-utils'

const call = (toolName: string, args: Record<string, unknown>) => ({
  toolCallId: 't1',
  toolName,
  toolArgs: JSON.stringify(args),
})

describe('summarizeApprovalToolCall (workflow and trigger tools)', () => {
  it('reads cron_expression for schedule_workflow', () => {
    expect(
      summarizeApprovalToolCall(
        call('schedule_workflow', { workflow_id: 'w1', cron_expression: '*/2 * * * *', timezone: 'UTC' }),
      ),
    ).toBe('w1 · cron */2 * * * * · UTC')
  })

  it('summarizes create_trigger', () => {
    expect(
      summarizeApprovalToolCall(
        call('create_trigger', {
          name: 'Daily',
          trigger_type: 'cron',
          cron_expression: '0 9 * * *',
          cron_timezone: 'Europe/London',
          workflow_id: 'w1',
        }),
      ),
    ).toBe('“Daily” · cron 0 9 * * * · Europe/London · workflow w1')
    expect(summarizeApprovalToolCall(call('create_trigger', { name: 'Hook', trigger_type: 'webhook' }))).toBe(
      '“Hook” · webhook',
    )
  })

  it('summarizes delete_trigger and platform agent tools', () => {
    expect(summarizeApprovalToolCall(call('delete_trigger', { trigger_id: 'tr1' }))).toBe('tr1')
    expect(summarizeApprovalToolCall(call('platform_create_agent', { name: 'Scout' }))).toBe('Scout')
    expect(summarizeApprovalToolCall(call('platform_update_agent', { agent_id: 'a1' }))).toBe('a1')
  })
})
