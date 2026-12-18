import { recordResult, testDefinitionChanged, traceState, unaffectedSamples } from '@/components/deployments/studio/testing/trace-history'
import { create } from 'zustand'
import { starters } from '@/components/deployments/studio/starters'
import { owner } from '@/components/deployments/studio/utils/agent-bindings'
import { workflowGraph } from '@/components/deployments/studio/utils/draft'
import { evaluate, MAX_CASES, newCase, newCheck, toolCase, toolInputObject, validateCase, type Pins, type RunResult, type TestCase } from '@/components/deployments/studio/testing/cases'
import { streamWorkflowTest } from '@/server/workflow-execution'
import { useStudioStore } from '@/stores/studio-store'
import { listWorkflowExecutions } from '@/server/workflow-executions'
import type { WorkflowExecution } from '@/server/workflow-executions'

export interface ExecutionEvent {
  type:
    | 'node.started'
    | 'node.completed'
    | 'node.error'
    | 'chunk'
    | 'done'
    | 'error'
    | 'agent.browser.started'
    | 'agent.browser.ready'
    | 'agent.browser.navigate'
    | 'agent.browser.action'
    | 'agent.browser.snapshot'
    | 'agent.browser.error'
    | 'agent.browser.closed'
    | `agent.${string}`
  nodeId: string
  nodeType: string
  nodeLabel: string
  error?: string
  durationMs?: number
  timestamp?: number
  chunkContent?: string
  data?: Record<string, string>
}

export interface ChatMessage {
  role: 'user' | 'assistant'
  content: string
  audio?: string // base64 audio data
  audioFormat?: string // e.g. 'wav', 'mp3'
  audioContentType?: string // e.g. 'audio/wav'
}

export type StudioTab = 'tests' | 'chat' | 'browser' | 'trace' | 'nodes' | 'runs' | 'triggers'
type PanelPosition = 'right' | 'bottom'

interface ExecutionState {
  sessionWorkflowId: string | null // workflow this session belongs to
  messages: ChatMessage[]
  metadata: Record<string, string> // key-value metadata sent with each execution (e.g. auth headers)
  isExecuting: boolean
  events: ExecutionEvent[]
  activeNodeId: string | null
  completedNodeIds: string[]
  errorNodeId: string | null
  streamingContent: string
  executionError: string | null
  isTestPanelOpen: boolean
  abortController: AbortController | null
  panelPosition: PanelPosition
  activeTab: StudioTab

  suite: TestCase[]
  selectedCase: number
  pinnedOutputs: Pins
  live: boolean
  runningCase: string | null
  results: Record<string, RunResult>
  chatSample: string | null
  mappingSamples: ExecutionEvent[]
  replaceSuite: (cases: TestCase[], index: number, pins?: Pins) => void
  setPin: (id: string, value?: Pins[string]) => void
  setLive: (live: boolean) => void
  // Execution history
  executions: WorkflowExecution[]
  executionsTotal: number
  selectedExecutionId: string | null
  loadingExecutions: boolean
  currentExecutionId: string | null // ID of the live execution (from stream)

  // Actions
  sendMessage: (content: string) => Promise<void>
  run: (cases: TestCase[], chat?: boolean) => Promise<void>
  editCase: (patch: Partial<TestCase>) => void
  selectCase: (index: number) => void
  testThrough: (nodeId: string) => void
  addCase: (input?: string) => void
  caseFromRun: (input: string) => void
  setMetadata: (metadata: Record<string, string>) => void
  addEvent: (event: ExecutionEvent) => void
  openTestPanel: () => void
  closeTestPanel: () => void
  togglePanelPosition: () => void
  setActiveTab: (tab: StudioTab) => void
  cancelExecution: () => void
  reset: () => void
  clearMessages: () => void
  fetchExecutions: (
    workflowId: string,
    tenantId: string,
    opts?: { pageSize?: number; offset?: number; statusFilter?: string },
  ) => Promise<void>
  selectExecution: (executionId: string) => void
  clearSelectedExecution: () => void
}

const sessionDefaults = {
  messages: [] as ChatMessage[],
  metadata: {} as Record<string, string>,
  chatSample: null as string | null,
  mappingSamples: [] as ExecutionEvent[],
  isExecuting: false,
  events: [] as ExecutionEvent[],
  activeNodeId: null as string | null,
  completedNodeIds: [] as string[],
  errorNodeId: null as string | null,
  streamingContent: '',
  executionError: null as string | null,
  abortController: null as AbortController | null,
  currentExecutionId: null as string | null,
}

const getInitialPanelPosition = (): PanelPosition => {
  try {
    const stored = localStorage.getItem('studio-panel-position')
    if (stored === 'right' || stored === 'bottom') return stored
  } catch {}
  return 'right'
}

function freshSuite() {
  return {
    suite: [newCase(1)], selectedCase: 0, pinnedOutputs: {}, results: {}, live: false,
    runningCase: null,
  }
}

const stepDefaults = {
  chatSample: null as string | null, mappingSamples: [] as ExecutionEvent[],
  events: [] as ExecutionEvent[], activeNodeId: null, completedNodeIds: [] as string[],
  currentExecutionId: null, executionError: null, errorNodeId: null, streamingContent: '',
}

// Headers, case inputs and pins are intentionally memory-only. Do not send
// this state to Redux DevTools or carry it across workflows.
export const useExecutionStore = create<ExecutionState>()((set, get) => ({
      sessionWorkflowId: null,
      ...sessionDefaults,
      ...freshSuite(),
      isTestPanelOpen: false,
      panelPosition: getInitialPanelPosition(),
      activeTab: 'tests',
      executions: [],
      executionsTotal: 0,
      selectedExecutionId: null,
      loadingExecutions: false,

      replaceSuite: (suite, selectedCase, pinnedOutputs = get().pinnedOutputs) => {
        if (get().isExecuting || !suite[selectedCase]) return
        set({ ...stepDefaults, suite, selectedCase, pinnedOutputs, results: {}, live: false })
      },
      setLive: (live) => {
        if (get().isExecuting || get().live === live) return
        set({ ...stepDefaults, results: {}, live })
      },
      setPin: (id, value) => {
        const state = get()
        if (state.isExecuting) return
        const pins = { ...state.pinnedOutputs }
        if (value) pins[id] = value
        else delete pins[id]
        // Removing a substitute can make a previously blocked live call.
        set({ ...stepDefaults, pinnedOutputs: pins, results: {}, live: !!value && state.live })
      },
      addCase: (input = '') => {
        const { suite, isExecuting } = get()
        if (isExecuting || suite.length >= 100) return
        set({ ...stepDefaults, suite: [...suite, newCase(suite.length + 1, input)], selectedCase: suite.length, activeTab: 'tests' })
      },
      caseFromRun: (input) => {
        const { suite, isExecuting } = get()
        if (isExecuting || suite.length >= MAX_CASES) return
        // Copy just the input. A historic run must never arm live calls,
        // replay headers or submit work before the user reviews the case.
        const first = suite[0]
        const blank = suite.length === 1 && first.name === 'Case 1' && !first.input && !first.through &&
          first.variables === '{}' && !first.assertions.length && first.toolInputs === undefined
        const kept = blank ? [] : suite
        set({
          ...stepDefaults, live: false, metadata: {}, results: {}, selectedExecutionId: null,
          suite: [...kept, newCase(kept.length + 1, input)], selectedCase: kept.length, activeTab: 'tests',
        })
      },
      selectCase: (index) => {
        const { suite, results, isExecuting } = get()
        const test = suite[index]
        if (!test || isExecuting) return
        const report = results[test.id]
        set({
          ...stepDefaults, ...traceState(report?.trace?.events ?? []),
          selectedCase: index, executionError: report?.error ?? null,
        })
      },
      editCase: (patch) => {
        const { suite, selectedCase, isExecuting, results } = get()
        if (isExecuting) return
        const next = { ...results }
        delete next[suite[selectedCase].id]
        set({ ...(patch.input !== undefined || patch.variables !== undefined || patch.through !== undefined || patch.toolInputs !== undefined
          ? stepDefaults : {}),
          results: next, suite: suite.map((test, i) => i === selectedCase ? { ...test, ...patch } : test) })
      },
      testThrough: (through) => {
        if (get().isExecuting) return
        get().openTestPanel()
        const { suite, selectedCase } = get()
        const node = useStudioStore.getState().nodes.find((n) => n.id === through)
        const current = suite[selectedCase]
        if (node?.data.nodeType === 'agentTool') {
          const previous = suite.findIndex((test) => test.through === through && test.toolInputs !== undefined)
          if (previous >= 0) get().selectCase(previous)
          else {
            if (current.input || current.assertions.length || current.through || current.variables !== '{}') {
              if (suite.length >= 100) {
                set({ executionError: 'Remove a case before adding a tool test.', activeTab: 'tests' })
                return
              }
              get().addCase(current.input)
            }
            get().editCase({
              through, name: 'Test ' + node.data.label, variables: current.variables, toolInputs: toolCase(node),
              assertions: [{ ...newCheck('tool'), nodeId: through }],
            })
          }
          get().setLive(false)
        } else {
          if (current.toolInputs !== undefined) {
            if (suite.length >= 100) {
              set({ executionError: 'Remove a case before adding a step test.', activeTab: 'tests' })
              return
            }
            get().addCase(current.input)
            get().editCase({ variables: current.variables })
          }
          get().editCase({ through, toolInputs: undefined })
        }
        set({ activeTab: 'tests' })
      },
      sendMessage: async (input) => get().run([newCase(1, input)], true),
      run: async (cases, chat = false) => {
        const session = get()
        const snapshot = useStudioStore.getState()
        const { workflowId, nodes, edges, sessionVariables, tenantId } = snapshot
        if (!workflowId || !cases.length || session.isExecuting) return
        if (workflowId !== session.sessionWorkflowId || !nodes.length) {
          set({ executionError: 'Open a saved workflow with a Start step to test it.' })
          return
        }
        // Freeze the graph and options for the entire suite, even if the
        // editor changes while a slow provider responds.
        const graph = workflowGraph(nodes, edges)
        const controller = new AbortController()
        const current = () => get().abortController === controller && !controller.signal.aborted &&
          useStudioStore.getState().workflowId === workflowId && useStudioStore.getState().tenantId === tenantId
        const results = { ...session.results }
        for (const test of cases) delete results[test.id]
        set({ isExecuting: true, abortController: controller, results, ...stepDefaults })
        try {
          for (const test of cases) {
            if (!current()) return
            const user = { role: 'user' as const, content: test.input }
            const messages = chat ? [...session.messages, user] : [user]
            set({
              ...stepDefaults, chatSample: chat ? test.input : null, runningCase: chat ? null : test.id,
              ...(chat ? { messages } : {}),
            })
            let failure: string | undefined
            let valid = false
            try {
              const variables = validateCase(test, nodes, edges)
              valid = true
              for await (const event of streamWorkflowTest({
                ...graph, workflowId,
                messages: messages.map(({ role, content }) => ({ role, content })),
                variables: { ...sessionVariables, ...variables },
                ...(test.toolInputs !== undefined && { toolInputs: toolInputObject(test.toolInputs) }),
                metadata: session.metadata,
                pinnedOutputs: session.pinnedOutputs,
                stopAfterNodeId: test.through,
                allowExternalCalls: session.live,
              }, controller.signal)) {
                if (!current()) return
                get().addEvent(event)
              }
            } catch (err) {
              failure = err instanceof Error ? err.message : String(err)
            }
            if (!current()) return
            const { events } = get()
            const result = evaluate(valid ? test : { ...test, assertions: [] }, events, session.live, failure)
            const end = events.find((e) => e.type === 'done')
            const content = end?.data?.response_content ?? get().streamingContent
            const audio = events.find((e) => e.type === 'node.completed' && e.data?.type === 'audio' && e.data.audio)?.data
            if (testDefinitionChanged(snapshot, useStudioStore.getState())) {
              set({ ...stepDefaults, results: {}, executionError: 'Workflow changed during the run. Run again to test the current version.' })
              return
            }
            if (!chat) {
              set((s) => ({ results: recordResult(s.results, test.id, result, events) }))
            } else if (!result.error && (content || audio)) {
              set({ messages: [...messages, {
                role: 'assistant', content, audio: audio?.audio, audioFormat: audio?.format, audioContentType: audio?.content_type,
              }] })
            }
            set({ executionError: result.error ?? null, streamingContent: '', activeNodeId: null })
          }
        } finally {
          if (get().abortController === controller) {
            set({ isExecuting: false, activeNodeId: null, abortController: null, runningCase: null })
            if (!chat && cases.length > 1 && Object.keys(get().results).length) {
              const firstFailure = get().suite.findIndex((c) => get().results[c.id]?.success === false)
              get().selectCase(firstFailure >= 0 ? firstFailure : get().selectedCase)
            }
          }
        }
      },

      setMetadata: (metadata: Record<string, string>) => {
        if (!get().isExecuting) set({ ...stepDefaults, metadata, results: {}, live: false })
      },

      addEvent: (event: ExecutionEvent) => {
        set((state) => {
          const update: Partial<ExecutionState> = {
            events: [...state.events, event],
            currentExecutionId: state.currentExecutionId ?? event.data?.execution_id ?? null,
          }
          switch (event.type) {
            case 'node.started':
              update.activeNodeId = event.nodeId
              break
            case 'node.completed':
              update.activeNodeId = null
              update.completedNodeIds = [...state.completedNodeIds, event.nodeId]
              break
            case 'node.error':
              update.activeNodeId = null
              if (event.data?.recovered !== 'true') update.errorNodeId = event.nodeId
              break
            case 'chunk':
              update.streamingContent = state.streamingContent + (event.chunkContent || '')
              break
            case 'agent.browser.started':
              if (state.activeTab === 'chat') update.activeTab = 'browser'
              break
          }
          return update
        })
      },

      openTestPanel: () => {
        const state = get()
        const { workflowId: currentWorkflowId, starterId, nodes } = useStudioStore.getState()
        // Flush session if the workflow changed
        if (currentWorkflowId !== state.sessionWorkflowId) {
          if (state.abortController) {
            state.abortController.abort()
          }
          const example = starterId && starters().find((s) => s.id === starterId &&
            s.nodes.every((original) => nodes.some((n) => n.id === original.id && n.data.nodeType === original.data.nodeType)))
          set({
            ...sessionDefaults,
            ...freshSuite(),
            ...(example ? { suite: example.cases, pinnedOutputs: example.pins } : {}),
            sessionWorkflowId: currentWorkflowId,
            isTestPanelOpen: true,
            activeTab: 'tests',
            executions: [],
            executionsTotal: 0,
            selectedExecutionId: null,
            loadingExecutions: false,
          })
        } else {
          set({ isTestPanelOpen: true })
        }
      },
      closeTestPanel: () => {
        const state = get()
        if (state.abortController) {
          state.abortController.abort()
        }
        set({
          isTestPanelOpen: false,
          live: false,
          runningCase: null,
          activeNodeId: null,
          isExecuting: false,
          abortController: null,
        })
      },

      togglePanelPosition: () => {
        const current = get().panelPosition
        const next: PanelPosition = current === 'right' ? 'bottom' : 'right'
        try {
          localStorage.setItem('studio-panel-position', next)
        } catch {}
        set({ panelPosition: next })
      },

      setActiveTab: (tab: StudioTab) => set({ activeTab: tab }),

      cancelExecution: () => {
        const state = get()
        if (state.abortController) {
          state.abortController.abort()
        }
        set({
          isExecuting: false,
          activeNodeId: null,
          abortController: null,
          runningCase: null,
          streamingContent: '',
          executionError: 'Execution cancelled',
        })
      },

      clearMessages: () => {
        const state = get()
        if (state.abortController) {
          state.abortController.abort()
        }
        set({ ...sessionDefaults, runningCase: null, results: {}, live: false })
      },

      reset: () => {
        get().abortController?.abort()
        set({
          ...sessionDefaults,
          ...freshSuite(),
          sessionWorkflowId: null,
          isTestPanelOpen: false,
          activeTab: 'tests',
          executions: [],
          executionsTotal: 0,
          selectedExecutionId: null,
          loadingExecutions: false,
        })
      },

      fetchExecutions: async (workflowId, tenantId, opts) => {
        set({ loadingExecutions: true })
        try {
          const res = await listWorkflowExecutions(workflowId, tenantId, opts)
          if (get().sessionWorkflowId !== workflowId) return
          // Convert BigInt fields (int64 in proto) to Number so the store
          // is JSON-serializable — zustand devtools uses JSON.stringify
          // which throws on BigInt values.
          const executions = res.executions.map((e) => ({
            ...e,
            startedAt: Number(e.startedAt),
            completedAt: Number(e.completedAt),
          })) as unknown as WorkflowExecution[]
          if (opts?.offset && opts.offset > 0) {
            // Append for "load more"
            set((state) => ({
              executions: [...state.executions, ...executions],
              executionsTotal: res.total,
              loadingExecutions: false,
            }))
          } else {
            set({
              executions,
              executionsTotal: res.total,
              loadingExecutions: false,
            })
          }
        } catch (err) {
          console.error('Failed to fetch executions:', err)
          set({ loadingExecutions: false })
        }
      },

      selectExecution: (executionId) => {
        set({ selectedExecutionId: executionId })
      },

      clearSelectedExecution: () => {
        set({ selectedExecutionId: null })
      },
}))

export type { WorkflowExecution }

// Subscribe only while the editor is mounted. A graph edit invalidates
// reports, and removing a pinned node must not prevent future tests.
export function watchTestDefinition() {
  return useStudioStore.subscribe((current, previous) => {
    const session = useExecutionStore.getState()
    if (previous.workflowId !== current.workflowId || previous.tenantId !== current.tenantId) {
      session.reset()
      return
    }
    if (!testDefinitionChanged(previous, current)) return
    const pinnedOutputs = Object.fromEntries(Object.entries(session.pinnedOutputs).filter(([id]) => {
      const node = current.nodes.find((n) => n.id === id)
      if (!node || !previous.nodes.some((n) => n.id === id && n.data.nodeType === node.data.nodeType)) return false
      if (node.data.nodeType !== 'agentTool') return true
      const link = owner(id, current.edges)
      return link && link.source === owner(id, previous.edges)?.source
    }))
    // Stop the old stream before it starts another case. Never reuse consent
    // to make live calls after adding a tool or changing its destination.
    if (session.isExecuting) session.cancelExecution()
    useExecutionStore.setState({
      ...stepDefaults, pinnedOutputs, results: {}, live: false, chatSample: session.chatSample,
      mappingSamples: unaffectedSamples(previous, current, session.events.length ? session.events : session.mappingSamples),
      executionError: session.isExecuting ? 'Workflow changed during the run. Run again to test the current version.' : null,
    })
  })
}
