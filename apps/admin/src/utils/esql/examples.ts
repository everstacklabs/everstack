/** Fields offered beside the query editor; clicking one types "field:". */
export const EDITOR_FIELDS = [
    'status',
    'duration',
    'cost',
    'tokens',
    'model',
    'provider',
    'user',
    'session',
    'thread',
    'tag',
    'environment',
    'tool.name',
    'tool.error',
    'cache.hit',
    'ttft',
    'has',
]

/** Starting points shown in the query editor. Each must parse (examples.test.ts). */
export const EDITOR_EXAMPLES = [
    { q: 'duration>5s', note: 'slow' },
    { q: 'cost>=0.05', note: 'expensive' },
    { q: 'tool.error exists', note: 'a tool failed' },
    { q: 'tag:beta user:u_8f21', note: 'both' },
    { q: 'tool.name:search -> tool.error exists', note: 'in order' },
]
