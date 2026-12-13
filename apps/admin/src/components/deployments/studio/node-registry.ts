import {
  BookOpen, Boxes, Braces, Cable, Clock3, Combine, Cpu, FilePenLine, ListFilter, OctagonX, Split, Workflow, Wrench,
  Bell, Bot, Brain, Cloud, Code, Copy, Database, Gauge, GitBranch, GitFork,
  Globe, Mic, Play, Scale, Send, Shield, ShieldAlert, ShieldCheck, Volume2, Webhook,
} from 'lucide-react'
import type { HandleDef, NodeTypeMeta, StudioNodeType, SwitchRule } from './types'

// Default config factory functions for each node type
export const defaultStartConfig = () => ({
  systemPrompt: '',
})

export const defaultAuthConfig = () => ({
  mode: 'api_key' as const,
  headerName: 'Authorization',
})

export const defaultRateLimiterConfig = () => ({})

export const defaultCacheConfig = () => ({
  type: 'semantic',
  ttl: 3600,
  maxEntries: 1000,
  similarityThreshold: 0.95,
})

export const defaultRouterConfig = () => ({
  mappings: [] as Array<{ model: string; provider: string }>,
})

export const defaultLoadBalancerConfig = () => ({
  strategy: 'router',
  weights: [] as Array<{ provider: string; weight: number }>,
  fallback: '',
})

export const defaultInputGuardrailsConfig = () => ({
  piiDetection: false,
  promptInjection: false,
  contentFilter: false,
})

export const defaultOutputGuardrailsConfig = () => ({
  jailbreakDetection: false,
  hallucinationDetection: false,
  toxicityDetection: false,
})

export const defaultProviderConfig = () => ({
  providerType: 'openai',
  model: 'gpt-4o',
  baseUrl: '',
  maxTokens: 4096,
  functions: [] as string[],
})

export const defaultAgentConfig = () => ({
  agentId: '',
  agentName: '',
  useInline: false,
  inlineAgent: {
    name: '',
    model: '',
    systemPrompt: '',
    tools: [] as string[],
    temperature: 0.7,
    maxTokens: 4096,
    browser: {
      enabled: false,
      headless: true,
    },
  },
  maxIterations: 25,
  maxToolCallsPerTurn: 10,
  turnTimeout: '5m',
  contextMode: 'inherit' as const,
  memoryEnabled: false,
  memoryCollection: 'default',
  memoryTopK: 5,
  memoryMinScore: 0,
  memoryStoreResponses: false,
})

export const defaultFunctionConfig = () => ({
  functionId: '',
  functionName: '',
  functionMode: '',
  parameterMappings: {} as Record<string, string>,
  timeoutMs: 30000,
})

export const defaultResponseConfig = () => ({
  format: 'openai',
  streaming: true,
  includeUsage: true,
  includeTimings: false,
})

export const defaultHttpRequestConfig = () => ({
  method: 'GET',
  url: '',
  headers: {} as Record<string, string>,
  body: '',
  timeoutMs: 30000,
  responseVariable: 'response',
})

export const defaultWebhookConfig = () => ({
  url: '',
  method: 'POST',
  headers: {} as Record<string, string>,
  bodyTemplate: '',
  retries: 3,
  timeoutMs: 10000,
})

export const defaultIfElseConfig = () => ({
  conditionType: 'expression' as const,
  conditionExpression: '',
})

export const defaultStateConfig = () => ({
  operation: 'get' as 'get' | 'set' | 'detect_change',
  key: '',
  value: '',
  normalize: 'text' as 'text' | 'raw',
})

export const defaultNotifyConfig = () => ({
  target: 'channel' as 'channel' | 'webhook',
  channelConfigId: '',
  channelRef: '',
  webhookUrl: '',
  message: '',
})

export const defaultMemoryConfig = () => ({
  operation: 'query' as const,
  collection: 'default',
  contentSource: 'input' as const,
  chunkSize: 512,
  topK: 5,
  minScore: 0,
  outputVariable: 'memory_results',
})

// Node type metadata registry - all 14 types
export const defaultTTSConfig = () => ({
  provider: 'qwen',
  model: 'qwen3-tts-flash',
  voice: 'Cherry',
  voiceCloneProfileId: '',
  language: 'en',
  speed: 1.0,
  responseFormat: 'mp3',
  inputText: '',
  instructions: '',
  temperature: 0,
  topP: 0,
  stability: 0,
  similarity: 0,
  style: 0,
  enhancement: false,
  speakerBoost: 0,
})

export const defaultSTTConfig = () => ({
  provider: 'openai',
  model: 'whisper-1',
  language: '',
  responseFormat: 'json',
  timestampGranularities: [] as string[],
})

export const defaultVoiceCloneConfig = () => ({
  provider: 'qwen',
  model: 'qwen3-tts-vc-2026-01-22',
  voiceCloneProfileId: '',
  preferredName: '',
  inputText: '',
  speed: 1.0,
  instructions: '',
  temperature: 0,
  topP: 0,
  stability: 0,
  similarity: 0,
  style: 0,
  enhancement: false,
  speakerBoost: 0,
})

const input: HandleDef = { type: 'target', id: 'in', position: 'top' }
const output: HandleDef = { type: 'source', id: 'out', position: 'bottom', label: 'Out' }
const fallback: HandleDef = { type: 'source', id: 'fallback', position: 'bottom', label: 'Other' }
const firstCase: SwitchRule = { id: 'case1', label: 'Match', source: '$input', operator: 'equals', value: '' }

export const canRouteErrors = new Set<StudioNodeType>([
  'agent', 'httpRequest', 'webhook', 'notify', 'memory', 'function', 'mcpTool', 'subWorkflow', 'workspace', 'setFields', 'merge', 'items',
])

export const pinnable = new Set<StudioNodeType>([
  'agentTool', 'httpRequest', 'webhook', 'notify', 'function', 'provider', 'agent', 'memory',
  'mcpTool', 'subWorkflow', 'workspace', 'stt', 'tts', 'voiceClone',
])

export const NODE_REGISTRY: Record<StudioNodeType, NodeTypeMeta> = {
  start: {
    type: 'start',
    label: 'Start',
    category: 'input',
    color: '#059669', // emerald-600
    Icon: Play,
    handles: [{ type: 'source', id: 'out', position: 'bottom', label: 'Out' }],
    defaultConfig: defaultStartConfig(),
    maxInstances: 1,
  },
  auth: {
    type: 'auth',
    label: 'Auth',
    category: 'middleware',
    color: '#2563eb', // blue-600
    Icon: Shield,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultAuthConfig(),
  },
  rateLimiter: {
    type: 'rateLimiter',
    label: 'Rate Limiter',
    category: 'middleware',
    color: '#d97706', // amber-600
    Icon: Gauge,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultRateLimiterConfig(),
  },
  cache: {
    type: 'cache',
    label: 'Cache',
    category: 'middleware',
    color: '#0891b2', // cyan-600
    Icon: Database,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'hit', position: 'bottom', label: 'Hit' },
      { type: 'source', id: 'miss', position: 'bottom', label: 'Miss' },
    ],
    defaultConfig: defaultCacheConfig(),
  },
  router: {
    type: 'router',
    label: 'Router',
    category: 'processing',
    color: '#9333ea', // purple-600
    Icon: GitBranch,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultRouterConfig(),
  },
  loadBalancer: {
    type: 'loadBalancer',
    label: 'Load Balancer',
    category: 'processing',
    color: '#4f46e5', // indigo-600
    Icon: Scale,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultLoadBalancerConfig(),
  },
  inputGuardrails: {
    type: 'inputGuardrails',
    label: 'Input Guardrails',
    category: 'middleware',
    color: '#e11d48', // rose-600
    Icon: ShieldAlert,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'pass', position: 'bottom', label: 'Pass' },
      { type: 'source', id: 'block', position: 'bottom', label: 'Block' },
    ],
    defaultConfig: defaultInputGuardrailsConfig(),
  },
  outputGuardrails: {
    type: 'outputGuardrails',
    label: 'Output Guardrails',
    category: 'middleware',
    color: '#ea580c', // orange-600
    Icon: ShieldCheck,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'pass', position: 'bottom', label: 'Pass' },
      { type: 'source', id: 'block', position: 'bottom', label: 'Block' },
    ],
    defaultConfig: defaultOutputGuardrailsConfig(),
  },
  provider: {
    type: 'provider',
    label: 'Provider',
    category: 'ai',
    color: '#7c3aed', // violet-600
    Icon: Cloud,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultProviderConfig(),
  },
  agentModel: {
    type: 'agentModel', label: 'Chat model', category: 'agentResource', color: '#38bdf8', Icon: Cpu,
    handles: [{ type: 'target', id: 'binding', position: 'right' }], defaultConfig: { model: '', attempts: 1 },
  },
  agentMemory: {
    type: 'agentMemory', label: 'Agent memory', category: 'agentResource', color: '#a78bfa', Icon: Brain,
    handles: [{ type: 'target', id: 'binding', position: 'right' }],
    defaultConfig: { mode: 'history', turns: 5, collection: 'default', topK: 5, minScore: 0, storeResponses: false },
  },
  agentTool: {
    type: 'agentTool', label: 'Agent tool', category: 'agentResource', color: '#fb923c', Icon: Wrench,
    handles: [{ type: 'target', id: 'binding', position: 'left' }],
    defaultConfig: { kind: 'workspace', name: '', description: '', inputs: [], settings: { action: '', arguments: {} } },
  },
  agentSkill: {
    type: 'agentSkill', label: 'Skill', category: 'agentResource', color: '#2dd4bf', Icon: BookOpen,
    handles: [{ type: 'target', id: 'binding', position: 'left' }], defaultConfig: { name: '' },
  },
  agentOutput: {
    type: 'agentOutput', label: 'Output parser', category: 'agentResource', color: '#f472b6', Icon: Braces,
    handles: [{ type: 'target', id: 'binding', position: 'left' }],
    defaultConfig: { schema: { type: 'object', properties: { answer: { type: 'string' } }, required: ['answer'], additionalProperties: false } },
  },
  agent: {
    type: 'agent',
    label: 'Agent',
    description: 'Connect a model, memory, tools, skills, fallback and structured JSON output',
    category: 'ai',
    color: '#f59e0b', // amber-500
    Icon: Bot,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultAgentConfig(),
  },
  function: {
    type: 'function',
    label: 'Function',
    category: 'processing',
    color: '#0284c7', // sky-600
    Icon: Code,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultFunctionConfig(),
  },
  httpRequest: {
    type: 'httpRequest',
    label: 'HTTP Request',
    category: 'processing',
    color: '#f59e0b', // amber-500
    Icon: Globe,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultHttpRequestConfig(),
  },
  webhook: {
    type: 'webhook',
    label: 'Webhook',
    category: 'processing',
    color: '#8b5cf6', // violet-500
    Icon: Webhook,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultWebhookConfig(),
  },
  memory: {
    type: 'memory',
    label: 'Memory',
    category: 'ai',
    color: '#6366f1', // indigo-500
    Icon: Brain,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultMemoryConfig(),
  },
  ifElse: {
    type: 'ifElse',
    label: 'If/Else',
    category: 'logic',
    color: '#ec4899', // pink-500
    Icon: GitFork,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'true', position: 'bottom', label: 'True' },
      { type: 'source', id: 'false', position: 'bottom', label: 'False' },
    ],
    defaultConfig: defaultIfElseConfig(),
  },
  state: {
    type: 'state',
    label: 'State',
    category: 'logic',
    color: '#d946ef', // fuchsia-500
    Icon: Database,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultStateConfig(),
  },
  notify: {
    type: 'notify',
    label: 'Notify',
    category: 'output',
    color: '#0891b2', // cyan-600
    Icon: Bell,
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultNotifyConfig(),
  },
  setFields: {
    type: 'setFields', label: 'Set fields', category: 'data', color: '#0d9488', Icon: FilePenLine,
    description: 'Map data into typed variables',
    handles: [input, output], defaultConfig: { fields: { message: '{{$input}}' } },
  },
  items: {
    type: 'items', label: 'Transform list', category: 'data', color: '#0284c7', Icon: ListFilter,
    description: 'Filter, map, sort, deduplicate, limit, count, sum or flatten',
    handles: [input, output], defaultConfig: { operation: 'filter', source: '$input.items', field: '', operator: 'exists' },
  },
  merge: {
    type: 'merge', label: 'Merge data', category: 'data', color: '#6366f1', Icon: Combine,
    description: 'Combine objects, append, zip or join lists',
    handles: [input, output], defaultConfig: { operation: 'append', left: '$input.items', right: '$prev.items' },
  },
  switch: {
    type: 'switch', label: 'Switch', category: 'logic', color: '#db2777', Icon: Split,
    description: 'Take the first matching branch or a fallback',
    handles: [input, { ...output, id: firstCase.id, label: firstCase.label }, fallback], defaultConfig: { cases: [firstCase] },
  },
  wait: {
    type: 'wait', label: 'Wait', category: 'logic', color: '#ca8a04', Icon: Clock3,
    description: 'Delay the next step up to 60 seconds',
    handles: [input, output], defaultConfig: { seconds: 1 },
  },
  stop: {
    type: 'stop', label: 'Stop with error', category: 'logic', color: '#e11d48', Icon: OctagonX,
    description: 'End a run with a custom failure message',
    handles: [input], defaultConfig: { message: 'Stopped by workflow' },
  },
  mcpTool: {
    type: 'mcpTool', label: 'MCP tool', category: 'integrations', color: '#16a34a', Icon: Cable,
    description: 'Call a tool on a connected MCP server',
    handles: [input, output], defaultConfig: { serverId: '', toolName: '', arguments: {} },
  },
  workspace: {
    type: 'workspace', label: 'Everstack action', category: 'integrations', color: '#2563eb', Icon: Boxes,
    description: 'Use workspace services, storage, datasets and more',
    handles: [input, output], defaultConfig: { action: '', arguments: {} },
  },
  subWorkflow: {
    type: 'subWorkflow', label: 'Run workflow', category: 'integrations', color: '#7c3aed', Icon: Workflow,
    description: 'Call a published workflow once or loop over items',
    handles: [input, output], defaultConfig: { workflowId: '', forEach: false, source: '$prev.items', input: '', concurrency: 1 },
  },
  response: {
    type: 'response',
    label: 'Response',
    category: 'output',
    color: '#0d9488', // teal-600
    Icon: Send,
    handles: [{ type: 'target', id: 'in', position: 'top' }],
    defaultConfig: defaultResponseConfig(),
    maxInstances: 1,
  },
  tts: {
    type: 'tts',
    label: 'Text to Speech',
    category: 'ai',
    color: '#14b8a6', // teal-500
    Icon: Volume2,
    requiredTier: 'Pro',
    featureKey: 'voice',
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultTTSConfig(),
  },
  stt: {
    type: 'stt',
    label: 'Speech to Text',
    category: 'ai',
    color: '#f97316', // orange-500
    Icon: Mic,
    requiredTier: 'Pro',
    featureKey: 'voice',
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultSTTConfig(),
  },
  voiceClone: {
    type: 'voiceClone',
    label: 'Voice Clone',
    category: 'ai',
    color: '#a855f7', // purple-500
    Icon: Copy,
    requiredTier: 'Pro',
    featureKey: 'voice',
    handles: [
      { type: 'target', id: 'in', position: 'top' },
      { type: 'source', id: 'out', position: 'bottom', label: 'Out' },
    ],
    defaultConfig: defaultVoiceCloneConfig(),
  },
}

// Get registry entries grouped by category
export const NODE_CATEGORIES: Array<{
  category: string
  label: string
  nodes: NodeTypeMeta[]
}> = [
  {
    category: 'input',
    label: 'Input',
    nodes: Object.values(NODE_REGISTRY).filter((n) => n.category === 'input'),
  },
  {
    category: 'middleware',
    label: 'Middleware',
    nodes: Object.values(NODE_REGISTRY).filter(
      (n) => n.category === 'middleware',
    ),
  },
  {
    category: 'ai',
    label: 'AI',
    nodes: Object.values(NODE_REGISTRY).filter((n) => n.category === 'ai'),
  },
  {
    category: 'processing',
    label: 'Processing',
    nodes: Object.values(NODE_REGISTRY).filter(
      (n) => n.category === 'processing',
    ),
  },
  {
    category: 'integrations',
    label: 'Integrations',
    nodes: Object.values(NODE_REGISTRY).filter((n) => n.category === 'integrations'),
  },
  {
    category: 'data',
    label: 'Data',
    nodes: Object.values(NODE_REGISTRY).filter((n) => n.category === 'data'),
  },
  {
    category: 'logic',
    label: 'Logic',
    nodes: Object.values(NODE_REGISTRY).filter((n) => n.category === 'logic'),
  },
  {
    category: 'output',
    label: 'Output',
    nodes: Object.values(NODE_REGISTRY).filter((n) => n.category === 'output'),
  },
]

// Get default config for a node type
export function getDefaultConfig(type: StudioNodeType) {
  return structuredClone(NODE_REGISTRY[type]?.defaultConfig ?? {})
}

const STATE_CHANGE_HANDLES: HandleDef[] = [
  { type: 'target', id: 'in', position: 'top' },
  { type: 'source', id: 'changed', position: 'bottom', label: 'Changed' },
  { type: 'source', id: 'unchanged', position: 'bottom', label: 'Unchanged' },
]

/**
 * Handles for a node instance. Most types have fixed handles; a State node in
 * detect_change mode branches to Changed / Unchanged instead of Out.
 */
export function getNodeHandles(
  type: StudioNodeType,
  config?: unknown,
): HandleDef[] {
  const meta = NODE_REGISTRY[type] ?? NODE_REGISTRY.start
  if (
    type === 'state' &&
    (config as { operation?: string } | undefined)?.operation === 'detect_change'
  ) {
    return STATE_CHANGE_HANDLES
  }
  const options = config as { cases?: SwitchRule[]; onError?: string } | undefined
  if (type === 'switch' && Array.isArray(options?.cases)) {
    return [input, ...options.cases.filter((c) => c?.id).map((rule, i) => ({
      ...output, id: rule.id, label: rule.label || 'Case ' + (i + 1),
    })), fallback]
  }
  if (canRouteErrors.has(type) && options?.onError === 'branch') {
    return [...meta.handles, { ...output, id: 'error', label: 'Error' }]
  }
  return meta.handles
}

/**
 * Drops edges leaving `nodeId` from a source handle the node no longer has
 * (e.g. a State node switched from detect_change to get). Edges without a
 * source handle are kept; the canvas resolves them to the default handle.
 */
export function pruneEdgesForNodeHandles<E extends { source: string; sourceHandle?: string | null }>(
  edges: E[],
  nodeId: string,
  type: StudioNodeType,
  config: unknown,
): E[] {
  if (type !== 'state' && type !== 'switch' && !canRouteErrors.has(type)) return edges
  const valid = new Set(
    getNodeHandles(type, config)
      .filter((h) => h.type === 'source')
      .map((h) => h.id),
  )
  const next = edges.filter(
    (e) => e.source !== nodeId || !e.sourceHandle || (type === 'agent' && e.sourceHandle.startsWith('ai:')) || valid.has(e.sourceHandle),
  )
  return next.length === edges.length ? edges : next
}

/**
 * Default config for a node shown without its stored config (agent workflow
 * previews). A State node whose outgoing edges use Changed/Unchanged is shown
 * in detect_change mode so those branches keep their handles.
 */
export function previewNodeConfig(
  type: StudioNodeType,
  nodeId: string,
  edges: Array<{ source: string; sourceHandle?: string | null; source_handle?: string | null }>,
): Record<string, unknown> {
  const config = getDefaultConfig(type) as Record<string, unknown>
  const outputs = edges.filter((edge) => edge.source === nodeId)
    .map((edge) => edge.sourceHandle ?? edge.source_handle)
  if (type === 'switch') {
    config.cases = [...new Set(outputs)].filter((id) => id && id !== 'fallback').map((id) => ({ id, label: id }))
  }
  if (canRouteErrors.has(type) && outputs.includes('error')) config.onError = 'branch'
  if (type !== 'state') return config
  const branches = edges.some((e) => {
    if (e.source !== nodeId) return false
    const handle = e.sourceHandle ?? e.source_handle
    return handle === 'changed' || handle === 'unchanged'
  })
  return branches ? { ...config, operation: 'detect_change' } : config
}
