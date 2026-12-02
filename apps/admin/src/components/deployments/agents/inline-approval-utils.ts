export type InlineApprovalToolCall = {
  toolCallId: string
  toolName: string
  toolArgs: string
}

function parseArgs(raw: string): Record<string, unknown> {
  if (!raw.trim()) return {}
  try {
    const parsed = JSON.parse(raw) as unknown
    return parsed && typeof parsed === 'object' && !Array.isArray(parsed)
      ? (parsed as Record<string, unknown>)
      : {}
  } catch {
    return { arguments: raw }
  }
}

function firstString(
  args: Record<string, unknown>,
  ...keys: string[]
): string | null {
  for (const key of keys) {
    const value = args[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return null
}

function compactArgs(raw: string): string {
  let compact = raw.trim()
  try {
    compact = JSON.stringify(JSON.parse(raw))
  } catch {
    // Keep malformed arguments visible to the reviewer.
  }
  if (!compact) return '{}'
  return compact.length > 180 ? `${compact.slice(0, 177)}...` : compact
}

export function summarizeApprovalToolCall(
  toolCall: InlineApprovalToolCall,
): string {
  const args = parseArgs(toolCall.toolArgs)
  const workflowRef = firstString(
    args,
    'workflow_name',
    'workflowName',
    'workflow_id',
    'workflowId',
    'name',
  )

  switch (toolCall.toolName) {
    case 'create_workflow': {
      const name = firstString(args, 'name', 'workflow_name', 'workflowName')
      const nodes = Array.isArray(args.nodes) ? args.nodes.length : null
      const detail = [
        name ? `“${name}”` : null,
        nodes !== null ? `${nodes} step${nodes === 1 ? '' : 's'}` : null,
      ]
        .filter(Boolean)
        .join(', ')
      return detail || compactArgs(toolCall.toolArgs)
    }
    case 'schedule_workflow': {
      const cron = firstString(args, 'cron_expression', 'cron', 'schedule')
      const timezone = firstString(args, 'timezone', 'time_zone', 'timeZone')
      return (
        [workflowRef, cron ? `cron ${cron}` : null, timezone]
          .filter(Boolean)
          .join(' · ') || compactArgs(toolCall.toolArgs)
      )
    }
    case 'update_workflow':
    case 'publish_workflow':
    case 'run_workflow':
      return workflowRef || compactArgs(toolCall.toolArgs)
    case 'create_trigger': {
      const name = firstString(args, 'name')
      const type = firstString(args, 'trigger_type')
      const cron = firstString(args, 'cron_expression')
      const timezone = firstString(args, 'cron_timezone')
      const target = firstString(args, 'workflow_id')
      return (
        [
          name ? `“${name}”` : null,
          cron ? `cron ${cron}` : type,
          timezone,
          target ? `workflow ${target}` : null,
        ]
          .filter(Boolean)
          .join(' · ') || compactArgs(toolCall.toolArgs)
      )
    }
    case 'delete_trigger':
      return (
        firstString(args, 'trigger_id', 'triggerId', 'id') ||
        compactArgs(toolCall.toolArgs)
      )
    case 'platform_create_agent':
    case 'platform_update_agent':
      return (
        firstString(args, 'name', 'agent_name', 'agentName', 'agent_id', 'agentId') ||
        compactArgs(toolCall.toolArgs)
      )
    case 'platform_delete_agent':
      return (
        firstString(
          args,
          'agent_name',
          'agentName',
          'agent_id',
          'agentId',
          'name',
        ) || compactArgs(toolCall.toolArgs)
      )
    default:
      return compactArgs(toolCall.toolArgs)
  }
}
