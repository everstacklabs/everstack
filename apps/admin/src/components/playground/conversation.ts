import {
  rowMessages,
  taskVariables,
  type CellState,
} from '@/stores/playground-run-store'
import {
  newId,
  type PlaygroundVariant,
  type ComposerMessage,
  type GridRow,
} from '@/stores/playground-store'

export function draftMessage(task: PlaygroundVariant) {
  const last = task.messages.at(-1)
  return last?.role === 'user' ? last : undefined
}

export function withDraft(
  task: PlaygroundVariant,
  text: string,
): PlaygroundVariant {
  const last = draftMessage(task)
  const message: ComposerMessage = {
    id: last?.id ?? newId(),
    role: 'user',
    text,
  }
  return {
    ...task,
    messages: [...(last ? task.messages.slice(0, -1) : task.messages), message],
  }
}

// Once selected, a reply and its rendered context are literal conversation
// history. Do not substitute template syntax in model output on later turns.
export function followUp(
  task: PlaygroundVariant,
  reply: CellState,
  text: string,
  row: GridRow,
): PlaygroundVariant {
  if (!reply.request || reply.status !== 'done' || !reply.text)
    throw new Error('Choose a completed response')
  const history = reply.request.messages.filter((m) => m.role !== 'system')
  const instructions = rowMessages(row, task)
    .filter((m) => m.role === 'system')
    .map((m, i) => ({ ...m, id: 'system-' + i }))
  return {
    ...task,
    templating: 'none',
    messages: [
      ...instructions,
      ...history.map((m, i) => ({ ...m, id: 'history-' + i })),
      { id: 'answer', role: 'assistant', text: reply.text },
      { id: 'next', role: 'user', text },
    ],
  }
}

export function commonDraft(tasks: PlaygroundVariant[]) {
  const first = draftMessage(tasks[0])?.text ?? ''
  return tasks.every((t) => (draftMessage(t)?.text ?? '') === first)
    ? first
    : undefined
}

// A case must replay the same request. Only convert a plain first prompt to a
// variable when doing so would leave all existing cases untouched.
export function caseFromReply(
  reply: CellState,
  tasks: PlaygroundVariant[],
  hasCases: boolean,
) {
  const request = reply.request
  if (
    !request ||
    reply.status !== 'done' ||
    !reply.text ||
    !tasks.includes(request.variant)
  )
    return
  const { row, variant } = request
  if (tasks.some((v) => taskVariables(v).has('expected'))) return
  if (tasks.every((v) => taskVariables(v).has('input')) && row.input.trim()) {
    return { input: row.input, expected: reply.text }
  }
  const input = commonDraft(tasks)
  if (
    hasCases ||
    !input?.trim() ||
    tasks.some((v) => taskVariables(v).size || v.templating === 'none') ||
    !draftMessage(variant)
  )
    return
  return {
    input,
    expected: reply.text,
    variants: tasks.map((v) => withDraft(v, '{{input}}')),
  }
}

// Adding a model after a reply should not bill the existing models again.
// Replay the rendered input, including the selected branch's earlier turns.
export function additionalComparisons(
  tasks: PlaygroundVariant[],
  results: CellState[],
) {
  const source = results[0]?.request
  if (!source || !source.messages.length || results.length >= tasks.length)
    return []
  if (
    results.some(
      (r, i) =>
        r.request?.variant.id !== tasks[i].id ||
        JSON.stringify(r.request?.messages) !== JSON.stringify(source.messages),
    )
  )
    return []
  return tasks
    .slice(results.length)
    .filter((t) => t.type === 'prompt' && t.model)
    .map((t) => ({
      ...t,
      templating: 'none' as const,
      messages: source.messages.map((m, i) => ({ ...m, id: 'replay-' + i })),
    }))
}
