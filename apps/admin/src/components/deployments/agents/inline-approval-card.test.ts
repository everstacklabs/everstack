import { describe, expect, it } from 'vitest'
import { summarizeApprovalToolCall } from './inline-approval-utils'
import { pendingApprovalFromEvents } from '@/stores/agent-session-store'
import type { AgentStreamEvent } from '@/lib/sse-utils'

function approvalEvent(overrides: Partial<AgentStreamEvent>): AgentStreamEvent {
  return {
    type: 'approval.requested',
    sessionId: 'session-1',
    turnNumber: 2,
    textDelta: '',
    toolCallId: '',
    toolName: '',
    toolArgs: '',
    toolResult: '',
    toolSuccess: false,
    toolDurationMs: 0,
    finishReason: '',
    error: '',
    promptTokens: 0,
    completionTokens: 0,
    totalTokens: 0,
    reviewId: 'review-1',
    approvalAction: '',
    pendingToolCalls: [
      {
        toolCallId: 'tool-1',
        toolName: 'create_workflow',
        toolArgs: '{"name":"Monitor","nodes":[{},{}]}',
      },
    ],
    sandboxId: '',
    sandboxExitCode: 0,
    sandboxDurationMs: 0,
    fallbackFromModel: '',
    fallbackToModel: '',
    fallbackAttempt: 0,
    userInputId: '',
    ...overrides,
  }
}

describe('inline approval summaries', () => {
  it('summarizes workflow creation by name and step count', () => {
    expect(
      summarizeApprovalToolCall({
        toolCallId: 'tool-1',
        toolName: 'create_workflow',
        toolArgs: '{"name":"Site monitor","nodes":[{},{},{}]}',
      }),
    ).toBe('“Site monitor”, 3 steps')
  })

  it('summarizes workflow schedules with cron and timezone', () => {
    expect(
      summarizeApprovalToolCall({
        toolCallId: 'tool-2',
        toolName: 'schedule_workflow',
        toolArgs:
          '{"workflow_id":"workflow-1","cron":"0 9 * * *","timezone":"Asia/Kolkata"}',
      }),
    ).toBe('workflow-1 · cron 0 9 * * * · Asia/Kolkata')
  })
})

describe('pending approval stream state', () => {
  it('records the requested review and tool calls', () => {
    expect(pendingApprovalFromEvents([approvalEvent({})])).toEqual({
      reviewId: 'review-1',
      turnNumber: 2,
      toolCalls: [
        {
          toolCallId: 'tool-1',
          toolName: 'create_workflow',
          toolArgs: '{"name":"Monitor","nodes":[{},{}]}',
        },
      ],
    })
  })

  it('clears only when the matching review resolves', () => {
    expect(
      pendingApprovalFromEvents([
        approvalEvent({}),
        approvalEvent({ type: 'approval.resolved', reviewId: 'stale-review' }),
      ]),
    ).not.toBeNull()

    expect(
      pendingApprovalFromEvents([
        approvalEvent({}),
        approvalEvent({ type: 'approval.resolved', approvalAction: 'deny' }),
      ]),
    ).toBeNull()
  })
})
