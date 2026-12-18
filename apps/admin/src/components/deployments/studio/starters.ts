import { defaultAgentConfig, getDefaultConfig } from './node-registry'
import type { PortId } from './utils/agent-bindings'
import type { NodeConfig, StudioEdge, StudioNode, StudioNodeType } from './types'
import { newCase, newCheck, type Assertion, type Pins, type TestCase } from './testing/cases'

export interface Starter {
    id: string
    name: string
    summary: string
    icon: StudioNodeType
    nodes: StudioNode[]
    edges: StudioEdge[]
    cases: TestCase[]
    pins: Pins
}

function step(type: StudioNodeType, id: string, label: string, row: number, config: Partial<NodeConfig> = {}, x = 0): StudioNode {
    return { id, type: 'studioNode', position: { x, y: row * 145 },
        data: { label, nodeType: type, isConfigured: true, config: { ...getDefaultConfig(type), ...config } as NodeConfig } }
}
function link(source: string, target: string, sourceHandle = 'out'): StudioEdge {
    return { id: [source, sourceHandle, target].join('-'), type: 'studioEdge', source, sourceHandle, target, targetHandle: 'in' }
}
function bind(sourceHandle: PortId, target: string): StudioEdge {
    return { ...link('triage', target, sourceHandle), targetHandle: 'binding' }
}
function sequence(...ids: string[]) {
    return ids.slice(1).map((target, i) => link(ids[i], target))
}
const start = (config: Partial<NodeConfig> = {}) => step('start', 'start', 'Start', 0, config)
const respond = (row: number, template: string) => step('response', 'reply', 'Response', row, { template, streaming: false })
const sample = (name: string, input: string, ...assertions: Assertion[]): TestCase => ({ ...newCase(1, input), name, assertions })
const branch = (nodeId: string, expected: string) => ({ ...newCheck('branch', expected), nodeId })

// Make a fresh graph for each creation. Example data lives only in the test
// session, so a published step can never return a template's sample output.
export function starters(): Starter[] {
    return [
        {
            id: 'orders', name: 'Route orders', icon: 'switch', summary: 'Total the line items and route large orders for review.',
            nodes: [
                start({ variables: { threshold: 100 } }),
                step('items', 'total', 'Order total', 1, { operation: 'sum', source: '$input.items', field: 'price' }),
                step('switch', 'route', 'Needs review?', 2, { cases: [
                    { id: 'review', label: 'Review', source: '$prev.value', operator: 'gte', value: '{{$var.threshold}}' },
                ] }),
                step('setFields', 'large', 'Send to review', 3, { fields: { status: 'Review' } }, -148),
                step('setFields', 'small', 'Accept order', 3, { fields: { status: 'Accepted' } }, 148),
                respond(4, '{{$var.status}} · {{$node.total.value}}'),
            ],
            edges: [...sequence('start', 'total', 'route'), link('route', 'large', 'review'), link('route', 'small', 'fallback'), link('large', 'reply'), link('small', 'reply')],
            cases: [
                sample('Above threshold', '{"items":[{"price":75},{"price":55}]}', branch('route', 'review'), newCheck('equals', 'Review · 130')),
                sample('Small order', '{"items":[{"price":40}]}', branch('route', 'fallback'), newCheck('equals', 'Accepted · 40')),
                { ...sample('Override the threshold', '{"items":[{"price":40}]}', newCheck('equals', 'Review · 40')), variables: '{"threshold":40}' },
            ],
            pins: {},
        },
        {
            id: 'inventory', name: 'Find low stock', icon: 'httpRequest', summary: 'Page through an API and keep only items below a stock limit.',
            nodes: [
                start({ variables: { minimum: 10 } }),
                step('httpRequest', 'fetch', 'Read inventory', 1, { url: 'https://api.example.com/inventory', query: { warehouse: '{{$input.warehouse}}' },
                    retries: 2, pagination: { mode: 'cursor', parameter: 'after', itemsPath: 'items', cursorPath: 'next', maxPages: 5, startPage: 1 } }),
                step('items', 'low', 'Below minimum', 2, { operation: 'filter', source: '$prev.items', field: 'stock', operator: 'lt', value: '{{$var.minimum}}' }),
                step('items', 'shape', 'Restock list', 3, { operation: 'map', source: '$prev.items', fields: { sku: '{{$item.sku}}', remaining: '{{$item.stock}}' } }),
                respond(4, '{{$prev.items}}'),
            ],
            edges: sequence('start', 'fetch', 'low', 'shape', 'reply'),
            cases: [
                sample('Reorder one item', '{"warehouse":"North"}', newCheck('json', '[{"sku":"A1","remaining":3}]')),
                { ...sample('All stocked', '{"warehouse":"North"}', newCheck('json', '[]')), variables: '{"minimum":2}' },
            ],
            pins: { fetch: { status_code: 200, items: [{ sku: 'A1', stock: 3 }, { sku: 'B2', stock: 14 }], count: 2, pages: 1, limited: false } },
        },
        {
            id: 'triage', name: 'Triage a ticket', icon: 'agent', summary: 'Connect a model, memory, issue search and a skill. Test with a pinned answer.',
            nodes: [
                start({ skills: [{ name: 'triage', description: 'Assign support tickets to a queue.', content: 'Use billing for invoices or disputed charges, access for sign-in, and help for other requests. Return only JSON with queue and summary fields.' }] }),
                step('agent', 'triage', 'Classify ticket', 1, { useInline: true, inheritSkills: false,
                    inputTemplate: 'Ticket from {{$input.name}}. {{$input.request}}',
                    inlineAgent: { ...defaultAgentConfig().inlineAgent, name: 'Support triage', systemPrompt: 'Use the triage skill to classify the ticket. Follow the skill’s JSON format.' } }, -36),
                step('agentModel', 'chat_model', 'Chat model', 0.75, { model: '' }, -300),
                step('agentMemory', 'history', 'Conversation', 2, { mode: 'history', turns: 5 }, -300),
                step('agentTool', 'search_issues', 'Search issues', 0.75, {
                    kind: 'workspace', name: 'search_issues', description: 'Check for known service incidents when a customer reports an error. Never include personal data.',
                    settings: { action: '/everstack.issues.v1.IssuesService/ListIssues', arguments: { limit: 3 } },
                    inputs: [{ name: 'query', type: 'string', description: 'Short error signature or technical keyword', required: true }],
                }, 336),
                step('agentSkill', 'triage_skill', 'Support rules', 1.375, { name: 'triage' }, 336),
                step('agentOutput', 'classification', 'Classification', 2, { schema: {
                    type: 'object', properties: { queue: { type: 'string', enum: ['billing', 'access', 'help'] }, summary: { type: 'string' } },
                    required: ['queue', 'summary'], additionalProperties: false,
                } }, 336),
                step('setFields', 'ticket', 'Prepare handoff', 2.7, { fields: { queue: '{{$prev.structured.queue}}', subject: '{{$prev.structured.summary}}' } }),
                respond(3.7, '{{$var.queue}} · {{$var.subject}}'),
            ],
            edges: [...sequence('start', 'triage', 'ticket', 'reply'), bind('ai:model', 'chat_model'), bind('ai:memory', 'history'),
                bind('ai:tool', 'search_issues'), bind('ai:skill', 'triage_skill'), bind('ai:output', 'classification')],
            cases: [sample('Invoice question', '{"name":"Lee","request":"My invoice has two charges."}',
                newCheck('equals', 'billing · Duplicate charge'), { ...newCheck('field', '"billing"'), nodeId: 'triage', path: 'structured.queue' },
                 { ...newCheck('field', '"billing"'), nodeId: 'ticket', path: 'queue' })],
            pins: { triage: { content: '{"queue":"billing","summary":"Duplicate charge"}' } },
        },
        {
            id: 'merge', name: 'Match accounts', icon: 'merge', summary: 'Join two lists by ID and shape a new record for each match.',
            nodes: [
                start(),
                step('merge', 'join', 'Match by ID', 1, { operation: 'join', left: '$input.people', right: '$input.accounts', field: 'id' }),
                step('items', 'shape', 'Select fields', 2, { operation: 'map', source: '$prev.items', fields: { name: '{{$item.left.name}}', plan: '{{$item.right.plan}}' } }),
                respond(3, '{{$prev.items}}'),
            ],
            edges: sequence('start', 'join', 'shape', 'reply'),
            cases: [
                sample('One match', '{"people":[{"id":1,"name":"Dan"},{"id":2,"name":"Ali"}],"accounts":[{"id":2,"plan":"Pro"}]}', newCheck('json', '[{"name":"Ali","plan":"Pro"}]')),
                sample('Ambiguous accounts', '{"people":[{"id":1}],"accounts":[{"id":1},{"id":1}]}', newCheck('error', 'right join keys must be unique')),
            ],
            pins: {},
        },
        {
            id: 'monitor', name: 'Monitor a change', icon: 'state', summary: 'Compare a value with the last run and notify a channel on change.',
            nodes: [
                start(),
                step('state', 'check', 'Compare release', 1, { operation: 'detect_change', key: 'release', value: '{{$input.version}}', normalize: 'raw' }),
                step('notify', 'alert', 'Notify channel', 2, { target: 'channel', message: 'New release {{$var.release}}' }, -144),
                step('setFields', 'quiet', 'No change', 2, { fields: { sent: false } }, 144),
                respond(3, 'Release {{$var.release}} · changed {{$node.check.changed}}'),
            ],
            edges: [link('start', 'check'), link('check', 'alert', 'changed'), link('check', 'quiet', 'unchanged'), link('alert', 'reply'), link('quiet', 'reply')],
            cases: [sample('First observation', '{"version":"1.2.0"}', branch('check', 'unchanged'), { ...newCheck('skipped'), nodeId: 'alert' })],
            pins: { alert: { sent: true } },
        },
        {
            id: 'metrics', name: 'Look up a metric', icon: 'workspace', summary: 'Find an evaluation metric in the Everstack dataset catalog.',
            nodes: [
                start(),
                step('workspace', 'catalog', 'List builtin metrics', 1, { action: '/everstack.datasets.v1.DatasetService/ListBuiltinMetrics', arguments: {} }),
                step('items', 'match', 'Match by key', 2, { operation: 'filter', source: '$prev.metrics', field: 'key', operator: 'equals', value: '{{$input}}' }),
                respond(3, '{{$prev.items[0].name}}'),
            ],
            edges: sequence('start', 'catalog', 'match', 'reply'),
            cases: [sample('Answer quality', 'answer_relevancy', newCheck('equals', 'Answer Relevancy'))],
            pins: { catalog: { metrics: [{ key: 'answer_relevancy', name: 'Answer Relevancy' }, { key: 'faithfulness', name: 'Faithfulness' }] } },
        },
    ]
}
