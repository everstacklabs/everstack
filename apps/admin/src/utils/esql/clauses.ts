import type { EsqlNode, EsqlQuery } from './ast'
import { compileToListTracesParams } from './compile'
import { PRESETS } from './presets'

/**
 * Tier-2 transport: convert the AST nodes that can't map to flat list params
 * (span-scoped / EXISTS / tool.name / tokens.total) into structured clauses the
 * Go clause compiler executes as TraceId-membership subqueries. Fields the
 * backend does not yet handle stay in `unsupported` (the list reports a filter error).
 */

export type EsqlClause = {
    scope: 'any' | 'root'
    field: string
    op: string
    value: string
}

// Fields the Go clause compiler resolves today (traceClauseFieldExpr + the
// bespoke tool.error / cache.hit exists conditions).
const CLAUSE_FIELDS = new Set([
    'trace',
    'has',
    'agent',
    'model',
    'provider',
    'user',
    'session',
    'thread',
    'correlation',
    'status',
    'tool.name',
    'tokens.total',
    'tool.error',
    'fallback.attempt',
    'output',
    'cache.hit',
    'ttft',
])

function isSupported(field: string): boolean {
    return field.startsWith('metadata.') || CLAUSE_FIELDS.has(field)
}

function nodeToClause(node: EsqlNode): EsqlClause | null {
    const scope = (n: EsqlNode & { scope: string }) => (n.scope === 'root' ? 'root' : 'any')

    if (node.kind === 'exists') {
        if (!isSupported(node.field)) return null
        return { scope: scope(node), field: node.field, op: node.negated ? '!exists' : 'exists', value: '' }
    }
    if (node.kind === 'predicate') {
        if (!isSupported(node.field)) return null
        const op = node.op === ':' ? '=' : node.op
        if (op === 'contains' && node.field !== 'output') return null
        return { scope: scope(node), field: node.field, op, value: String(node.value) }
    }
    return null
}

export function compileToClauses(query: EsqlQuery): {
    params: Record<string, unknown>
    clauses: EsqlClause[]
    unsupported: EsqlNode[]
} {
    // Reuse compile's unsupported set: exactly the nodes not expressible as flat
    // params (root scope, tool.name, tokens.total, exists, etc.).
    const { params, unsupported } = compileToListTracesParams(query)
    const clauses: EsqlClause[] = []
    const stillUnsupported: EsqlNode[] = []
    for (const node of unsupported.flatMap((entry) =>
        entry.kind === 'preset' ? PRESETS[entry.id].expand() : [entry],
    )) {
        const clause = nodeToClause(node)
        if (clause) clauses.push(clause)
        else stillUnsupported.push(node)
    }
    return { params, clauses, unsupported: stillUnsupported }
}
