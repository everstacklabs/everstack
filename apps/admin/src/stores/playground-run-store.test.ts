import {
  additionalComparisons,
  caseFromReply,
  commonDraft,
  withDraft,
  followUp,
} from '@/components/playground/conversation'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { create } from '@everstack/client'
import {
  ChatCompletionResponseSchema,
  Role,
} from '@everstack/proto/everstack/gateway/v1/chat_pb'
import { completionRequest } from '@/server/playground'
import { scoreOutput } from '@/server/scoring'
import { streamWorkflowExecution } from '@/server/workflow-execution'
import {
  usePlaygroundStore,
  serializePlaygroundConfig,
  type PlaygroundVariant,
} from './playground-store'
import {
  usePlaygroundRunStore,
  taskReadinessError,
  rowMessages,
  datasetTask,
} from './playground-run-store'

const chat = vi.hoisted(() => vi.fn())
vi.mock('@/server', () => ({ createServerTransport: () => ({}) }))
vi.mock('@everstack/client', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@everstack/client')>()),
  createClientFor: () => () => ({ chatCompletion: chat }),
}))
vi.mock('@/server/scoring', () => ({ scoreOutput: vi.fn() }))
vi.mock('@/lib/active-org', () => ({ getActiveOrgId: () => 'org' }))
vi.mock('@/server/workflow-execution', () => ({
  streamWorkflowExecution: vi.fn(),
}))

const editor = usePlaygroundStore.getState
const runner = usePlaygroundRunStore.getState
const task: PlaygroundVariant = {
  id: 'a',
  type: 'prompt',
  model: '@test/model',
  temperature: 0,
  templating: 'mustache',
  messages: [{ id: 'm', role: 'user', text: 'Translate {{ input }}' }],
}
function chunk(text: string) {
  return create(ChatCompletionResponseSchema, {
    id: 'provider-completion-id',
    choices: [
      {
        message: {
          role: Role.ASSISTANT,
          content: [{ type: 'text', data: { case: 'text', value: text } }],
        },
      },
    ],
  })
}
beforeEach(() => {
  vi.resetAllMocks()
  const storage = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (key: string) => storage.get(key) ?? null,
    setItem: (key: string, value: string) => storage.set(key, value),
  })
  runner().clear()
  runner().clearGrid()
  usePlaygroundStore.setState({
    ...usePlaygroundStore.getInitialState(),
    variants: [task],
    sample: { id: 'sample', input: 'hello', expected: 'hola' },
  })
  chat.mockImplementation(async function* (_, options) {
    options.onHeader(new Headers({ 'x-correlation-id': 'gateway-request' }))
    yield chunk('ho')
    yield chunk('la')
    yield create(ChatCompletionResponseSchema, { usage: { totalTokens: 13 } })
  })
})

describe('playground execution', () => {
  it('preserves explicit zeroes and omits unset sampling fields', () => {
    const base = { model: 'test', messages: [] }
    expect(completionRequest(base).sampling).toBeUndefined()
    const req = completionRequest({ ...base, temperature: 0 })
    expect(req.sampling?.temperature).toBe(0)
    expect(req.sampling?.topP).toBeUndefined()
    expect(req.sampling?.maxTokens).toBeUndefined()
  })
  it('reads Connect message chunks and scores the rendered sample with its original task', async () => {
    editor().setScorerConfigIds(['match'])
    vi.mocked(scoreOutput).mockResolvedValue({ match: 1 })
    await runner().runSample([task], { 'everstack.source': 'playground' })
    expect(chat.mock.calls[0][0].messages[0].content[0].data.value).toBe(
      'Translate hello',
    )
    expect(scoreOutput).toHaveBeenCalledWith(
      expect.objectContaining({
        input: 'hello',
        output: 'hola',
        expectedOutput: 'hola',
      }),
    )
    editor().setMessageText('a', 'm', 'Edited')
    expect(runner().runs.a).toMatchObject({
      text: 'hola',
      status: 'done',
      scores: { match: 1 },
      tokens: 13,
      correlationId: 'gateway-request',
      request: { messages: [{ text: 'Translate hello' }] },
    })
    expect(runner().runs.a.traceId).toBeUndefined()
  })
  it('respects literal mode and rejects missing or unknown variables before sending', async () => {
    const blank = { id: 'empty', input: '' }
    await runner().runCell(blank, task, {})
    expect(runner().cells['empty:a'].status).toBe('error')
    expect(chat).not.toHaveBeenCalled()
    expect(rowMessages(blank, { ...task, templating: 'none' })[0].text).toBe(
      'Translate {{ input }}',
    )
    expect(
      taskReadinessError({
        ...task,
        messages: [{ ...task.messages[0], text: '{{typo}}' }],
      }),
    ).toContain('typo')
  })
  it('uses structured input paths without appending a duplicate user turn or retaining stale dataset fields', () => {
    const nested = {
      ...task,
      messages: [
        { ...task.messages[0], text: '{{ context }} #{{input.ticket.id}}' },
      ],
    }
    editor().loadDataset({
      id: 'cases',
      name: 'Cases',
      rows: [
        {
          input: 'hello',
          inputFields: {
            content: 'hello',
            context: 'Support',
            ticket: { id: 0 },
          },
        },
      ],
    })
    const row = editor().rows[0]
    expect(datasetTask(nested)).toEqual(nested)
    expect(taskReadinessError(nested, row)).toBeNull()
    expect(rowMessages(row, nested)).toEqual([
      { role: 'user', text: 'Support #0' },
    ])
    editor().setRowInput(row.id, 'changed')
    expect(taskReadinessError(nested, editor().rows[0])).toContain('context')
    editor().setRowInput(row.id, '{"context":"New","ticket":{"id":3}}')
    expect(rowMessages(editor().rows[0], nested)[0].text).toBe('New #3')
  })
  it('keeps the generation if scoring fails', async () => {
    editor().setScorerConfigIds(['judge'])
    vi.mocked(scoreOutput).mockRejectedValue(new Error('judge offline'))
    await runner().runCell(editor().sample, task, {})
    expect(runner().cells['sample:a']).toMatchObject({
      status: 'done',
      text: 'hola',
      scoringError: 'judge offline',
    })
  })
  it('runs workflows without a model, falling back to the row input', async () => {
    const workflow: PlaygroundVariant = {
      ...task,
      type: 'workflow',
      model: '',
      workflow: { id: 'wf' },
      messages: [],
    }
    vi.mocked(streamWorkflowExecution).mockImplementation(async function* () {
      yield {
        type: 'done',
        nodeId: '',
        nodeType: '',
        nodeLabel: '',
        data: { response_content: 'workflow result' },
      }
    })
    usePlaygroundStore.setState({
      variants: [workflow],
      rows: [editor().sample],
    })
    await runner().runGrid({})
    expect(streamWorkflowExecution).toHaveBeenCalledWith(
      expect.objectContaining({
        messages: [{ role: 'user', content: 'hello' }],
      }),
      expect.anything(),
    )
    expect(runner().cells['sample:a'].text).toBe('workflow result')
  })
  it('invalidates only edited rows and tasks', async () => {
    editor().addVariant('a')
    const id = editor().variants[1].id
    usePlaygroundStore.setState({
      rows: [
        { id: 'one', input: 'one' },
        { id: 'two', input: 'two' },
      ],
    })
    await runner().runGrid({})
    editor().setRowInput('one', 'updated')
    runner().reconcile()
    expect(Object.keys(runner().cells)).toEqual(['two:a', 'two:' + id])
    editor().updateVariant(id, { temperature: 1 })
    runner().reconcile()
    expect(Object.keys(runner().cells)).toEqual(['two:a'])
  })
  it('aborts queued work, ignores late completions and isolates sample results', async () => {
    let release!: () => void
    const delayed = new Promise<void>((resolve) => {
      release = resolve
    })
    chat.mockImplementation(async function* () {
      await delayed
      yield chunk('late')
    })
    usePlaygroundStore.setState({
      rows: Array.from({ length: 10 }, (_, i) => ({
        id: String(i),
        input: 'test',
      })),
    })
    const grid = runner().runGrid({})
    const sample = runner().runSample([task], {})
    runner().stopGrid()
    expect(
      Object.values(runner().cells).filter((c) => c.status === 'aborted'),
    ).toHaveLength(10)
    expect(runner().runs.a.status).toBe('running')
    runner().clearGrid()
    runner().clear()
    release()
    await Promise.all([grid, sample])
    expect(chat).toHaveBeenCalledTimes(7)
    expect(runner().cells).toEqual({})
    expect(runner().runs).toEqual({})
  })
  it('loads settings into the selected copy and round-trips sample fields separately from scratch', () => {
    editor().addVariant('a')
    const id = editor().variants[1].id
    editor().loadConversation({
      variantId: id,
      messages: [{ role: 'user', text: 'new' }],
      settings: { topP: 0.4, maxTokens: 32, outputFormat: 'json_object' },
    })
    expect(editor().variants[0]).toEqual(task)
    const config = serializePlaygroundConfig()
    const scratch = localStorage.getItem('playground-composer')
    editor().hydrateFromConfig({ id: 'saved', name: 'Saved', config })
    expect(editor().sample.input).toBe('hello')
    expect(editor().variants[1]).toMatchObject({
      topP: 0.4,
      maxTokens: 32,
      outputFormat: 'json_object',
    })
    editor().setSample({ input: 'new input' })
    expect(localStorage.getItem('playground-composer')).toBe(scratch)
  })
})

describe('playground conversations and test cases', () => {
  it('keeps independent drafts until a shared prompt is applied', () => {
    const base = {
      ...task,
      messages: [{ id: 'sys', role: 'system' as const, text: 'Be concise' }],
    }
    const a = withDraft(base, 'First')
    const b = withDraft(base, 'Second')
    expect(commonDraft([a, b])).toBeUndefined()
    expect(commonDraft([a, withDraft(b, 'First')])).toBe('First')
    expect(a.messages[0]).toEqual(base.messages[0])
    expect(base.messages).toHaveLength(1)
  })
  it('continues the selected rendered turn across models without reinterpreting generated braces', async () => {
    await runner().runSample([task], {})
    const chosen = { ...runner().runs.a, text: 'Literal {{input}}' }
    const second = {
      ...task,
      id: 'b',
      model: '@other/model',
      messages: [
        { id: 'sys', role: 'system' as const, text: 'Use {{input}}' },
        ...task.messages,
      ],
    }
    const targets = [task, second].map((v) =>
      followUp(v, chosen, 'Why {{expected}}?', { id: 'new', input: 'other' }),
    )
    await runner().runSample(targets, {})
    const conversation = [
      { role: 'user', text: 'Translate hello' },
      { role: 'assistant', text: 'Literal {{input}}' },
      { role: 'user', text: 'Why {{expected}}?' },
    ]
    expect(runner().runs.a.request?.messages).toEqual(conversation)
    expect(runner().runs.b.request?.messages).toEqual([
      { role: 'system', text: 'Use other' },
      ...conversation,
    ])
    expect(chat.mock.calls[2][0].model).toBe(second.model)
    const again = followUp(task, runner().runs.b, 'And then?', editor().sample)
    expect(rowMessages(editor().sample, again)).toEqual([
      ...conversation,
      { role: 'assistant', text: 'hola' },
      { role: 'user', text: 'And then?' },
    ])
  })
  it('keeps replies after removing a model and retries only the requested snapshot', async () => {
    editor().setScorerConfigIds(['original'])
    const b = { ...task, id: 'b' }
    await runner().runSample([task, b], {})
    const original = runner().runs.a
    const request = runner().runs.b.request!
    editor().setScorerConfigIds(['changed'])
    editor().setSample({ input: 'other' })
    runner().reconcile()
    expect(runner().runs.b.status).toBe('done')
    await runner().runSample(
      [request.variant],
      {},
      request.row,
      request.scorerConfigIds,
    )
    expect(chat).toHaveBeenCalledTimes(3)
    expect(runner().runs.a).toBe(original)
    expect(runner().runs.b.request).toEqual(request)
    expect(scoreOutput).toHaveBeenLastCalledWith(
      expect.objectContaining({
        scorerConfigIds: ['original'],
        input: 'hello',
      }),
    )
  })
  it('runs only newly added models against the last rendered prompt', async () => {
    await runner().runSample([task], {})
    const first = runner().runs.a
    const next = additionalComparisons(
      [task, { ...task, id: 'b', model: '@other/model' }],
      [first],
    )
    editor().setSample({ input: 'other' })
    await runner().runSample(next, {})
    expect(chat).toHaveBeenCalledTimes(2)
    expect(runner().runs.a).toBe(first)
    expect(runner().runs.b.request?.messages).toEqual(first.request?.messages)
  })
  it('uses the row input even when instructions are plain, blank or literal', async () => {
    for (const [text, mode, output] of [
      ['Translate', 'mustache', ['Translate\n\nhello']],
      ['', 'mustache', ['hello']],
      ['Literal {{input}}', 'none', ['Literal {{input}}', 'hello']],
      ['{{input}}', 'mustache', ['hello']],
    ] as const) {
      await runner().runCell(
        editor().sample,
        withDraft({ ...task, templating: mode }, text),
        {},
      )
      expect(
        runner().cells['sample:a'].request?.messages.map((m) => m.text),
      ).toEqual(output)
    }
  })
  it('converts a first answer to a replayable case without rewriting other cases', async () => {
    const plain = withDraft(task, 'Hello')
    await runner().runSample([plain], {})
    const reply = runner().runs.a
    const converted = caseFromReply(reply, [plain], false)!
    expect(converted.expected).toBe('hola')
    expect(
      rowMessages(
        { id: 'one', input: converted.input },
        converted.variants![0],
      ),
    ).toEqual(reply.request?.messages)
    expect(caseFromReply(reply, [plain], true)).toBeUndefined()
    expect(caseFromReply(reply, [task], false)).toBeUndefined()
    await runner().runSample([task], {})
    expect(caseFromReply(runner().runs.a, [task], true)).toEqual({
      input: 'hello',
      expected: 'hola',
    })
  })
})
