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
        call('schedule_workflow', {
          workflow_id: 'w1',
          cron_expression: '*/2 * * * *',
          timezone: 'UTC',
        }),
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
    expect(
      summarizeApprovalToolCall(
        call('create_trigger', { name: 'Hook', trigger_type: 'webhook' }),
      ),
    ).toBe('“Hook” · webhook')
  })

  it('summarizes delete_trigger and platform agent tools', () => {
    expect(
      summarizeApprovalToolCall(call('delete_trigger', { trigger_id: 'tr1' })),
    ).toBe('tr1')
    expect(
      summarizeApprovalToolCall(
        call('platform_create_agent', { name: 'Scout' }),
      ),
    ).toBe('Scout')
    expect(
      summarizeApprovalToolCall(
        call('platform_update_agent', { agent_id: 'a1' }),
      ),
    ).toBe('a1')
  })

  it('uses only handler-read ids for existing resources', () => {
    expect(
      summarizeApprovalToolCall(
        call('update_workflow', {
          workflow_id: 'workflow-real',
          workflow_name: 'Model supplied decoy',
          name: 'Renamed workflow',
        }),
      ),
    ).toBe('workflow-real')
    expect(
      summarizeApprovalToolCall(
        call('platform_update_agent', {
          agent_id: 'agent-real',
          name: 'Model supplied decoy',
        }),
      ),
    ).toBe('agent-real')
  })

  it('labels stored workflow names separately from tool arguments', () => {
    expect(
      summarizeApprovalToolCall(
        call('publish_workflow', {
          workflow_id: 'workflow-1',
          workflow_name: 'Untrusted name',
        }),
        new Map([['workflow-1', 'Stored monitor']]),
      ),
    ).toBe('workflow-1 (Stored monitor)')
  })

  it('lists workflow nodes and outbound destinations', () => {
    expect(
      summarizeApprovalToolCall(
        call('create_workflow', {
          name: 'Monitor',
          nodes: [
            { type: 'start', label: 'Start' },
            {
              type: 'httpRequest',
              label: 'Fetch site',
              config: { url: 'https://everstack.ai/private?token=secret' },
            },
            {
              type: 'notify',
              label: 'Send alert',
              config: { target: 'channel', channelRef: 'C123' },
            },
          ],
        }),
      ),
    ).toBe(
      '“Monitor”\nstart: Start\nhttpRequest: Fetch site (everstack.ai)\nnotify: Send alert (channel C123)',
    )
  })

  it('shows update nodes and webhook hosts without paths', () => {
    expect(
      summarizeApprovalToolCall(
        call('update_workflow', {
          workflow_id: 'workflow-1',
          nodes: [
            {
              type: 'webhook',
              label: 'Deliver',
              config: { url: 'https://hooks.example.com/private?key=secret' },
            },
            {
              type: 'notify',
              label: 'Fallback',
              config: {
                target: 'webhook',
                webhookUrl: 'https://notify.example.com/path',
              },
            },
          ],
        }),
      ),
    ).toBe(
      'workflow-1\nwebhook: Deliver (hooks.example.com)\nnotify: Fallback (notify.example.com)',
    )
  })
})
