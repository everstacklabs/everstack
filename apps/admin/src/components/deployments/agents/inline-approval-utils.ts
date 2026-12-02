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

function asRecord(value: unknown): Record<string, unknown> | null {
  return value && typeof value === 'object' && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null
}

function destinationHost(raw: string | null): string | null {
  if (!raw) return null
  try {
    return new URL(raw).host || null
  } catch {
    return null
  }
}

function workflowIdentity(
  args: Record<string, unknown>,
  workflowNames?: ReadonlyMap<string, string>,
): string | null {
  const id = firstString(args, 'workflow_id')
  if (!id) return null
  const storedName = workflowNames?.get(id)?.trim()
  return storedName ? `${id} (${storedName})` : id
}

function summarizeWorkflowNodes(args: Record<string, unknown>): string[] {
  if (!Array.isArray(args.nodes)) return []
  return args.nodes.map((rawNode) => {
    const node = asRecord(rawNode)
    const type = node ? firstString(node, 'type') : null
    const label = node ? firstString(node, 'label') : null
    const config = node ? asRecord(node.config) : null
    const nodeType = type || 'unknown'
    const nodeLabel = label || '(unlabelled)'
    let destination: string | null = null

    if (config && (nodeType === 'httpRequest' || nodeType === 'webhook')) {
      destination = destinationHost(firstString(config, 'url'))
    } else if (config && nodeType === 'notify') {
      const target = firstString(config, 'target')
      if (target === 'channel') {
        const channelRef = firstString(config, 'channelRef')
        destination = channelRef ? `channel ${channelRef}` : null
      } else if (target === 'webhook') {
        destination = destinationHost(firstString(config, 'webhookUrl'))
      }
    }

    return `${nodeType}: ${nodeLabel}${destination ? ` (${destination})` : ''}`
  })
}

export function summarizeApprovalToolCall(
  toolCall: InlineApprovalToolCall,
  workflowNames?: ReadonlyMap<string, string>,
): string {
  const args = parseArgs(toolCall.toolArgs)
  const workflowRef = workflowIdentity(args, workflowNames)

  switch (toolCall.toolName) {
    case 'create_workflow': {
      const name = firstString(args, 'name')
      const lines = [
        name ? `“${name}”` : null,
        ...summarizeWorkflowNodes(args),
      ].filter((line): line is string => Boolean(line))
      return lines.join('\n') || compactArgs(toolCall.toolArgs)
    }
    case 'schedule_workflow': {
      const cron = firstString(args, 'cron_expression')
      const timezone = firstString(args, 'timezone')
      return (
        [workflowRef, cron ? `cron ${cron}` : null, timezone]
          .filter(Boolean)
          .join(' · ') || compactArgs(toolCall.toolArgs)
      )
    }
    case 'update_workflow': {
      const lines = [workflowRef, ...summarizeWorkflowNodes(args)].filter(
        (line): line is string => Boolean(line),
      )
      return lines.join('\n') || compactArgs(toolCall.toolArgs)
    }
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
      return firstString(args, 'trigger_id') || compactArgs(toolCall.toolArgs)
    case 'platform_create_agent':
      return firstString(args, 'name') || compactArgs(toolCall.toolArgs)
    case 'platform_update_agent':
    case 'platform_delete_agent':
      return firstString(args, 'agent_id') || compactArgs(toolCall.toolArgs)
    default:
      return compactArgs(toolCall.toolArgs)
  }
}
