/**
 * One icon and one tone per kind of trace or span, from the trace colour key
 * (`components/traces/trace-viz.ts`): model work in violet, tools and actions
 * in amber (workflow runs and their control steps are actions), data in
 * teal, and plumbing in neutral grey. Green is kept for
 * "finished OK", so checks (guardrails, scorers) are neutral.
 */
import {
    Activity,
    ArrowLeftRight,
    AudioLines,
    Binary,
    Bot,
    Box,
    Braces,
    DatabaseZap,
    Gauge,
    GitBranch,
    Globe,
    Monitor,
    Package,
    Plug,
    Repeat,
    Search,
    ShieldCheck,
    Sparkles,
    SquareTerminal,
    Waypoints,
    Workflow,
    Wrench,
    type LucideIcon,
} from 'lucide-react'
import { meaningTint, type Meaning } from '@/components/traces/trace-viz'
import { categoryFromSpanName, type SpanCategory } from './traces-common'

/** A kind's tone is a meaning from the colour key. */
export type KindTone = Extract<Meaning, 'model' | 'tool' | 'data' | 'neutral'>

/** Icon slot classes per tone: a faint tinted square, the glyph in the tone. */
export const TONE_CLASS: Record<KindTone, string> = {
    model: meaningTint.model.tile,
    tool: meaningTint.tool.tile,
    data: meaningTint.data.tile,
    neutral: meaningTint.neutral.tile,
}

/** Waterfall bar fill per tone: the tile's hue, solid enough to read at a glance. */
export const BAR_TONE_CLASS: Record<KindTone, string> = {
    model: meaningTint.model.bar,
    tool: meaningTint.tool.bar,
    data: meaningTint.data.bar,
    neutral: meaningTint.neutral.bar,
}

const KIND: Record<SpanCategory, { icon: LucideIcon; tone: KindTone; label: string }> = {
    provider: { icon: Sparkles, tone: 'model', label: 'LLM' },
    agent: { icon: Bot, tone: 'model', label: 'Agent' },
    embedding: { icon: Binary, tone: 'model', label: 'Embedding' },
    tool: { icon: Wrench, tone: 'tool', label: 'Tool' },
    tool_loop: { icon: Repeat, tone: 'tool', label: 'Tool loop' },
    function: { icon: Braces, tone: 'tool', label: 'Function' },
    sandbox: { icon: SquareTerminal, tone: 'tool', label: 'Sandbox' },
    browser: { icon: Globe, tone: 'tool', label: 'Browser' },
    computer: { icon: Monitor, tone: 'tool', label: 'Computer' },
    http: { icon: ArrowLeftRight, tone: 'tool', label: 'HTTP' },
    integration: { icon: Plug, tone: 'tool', label: 'Integration' },
    retriever: { icon: Search, tone: 'data', label: 'Retrieval' },
    cache: { icon: DatabaseZap, tone: 'data', label: 'Cache' },
    media: { icon: AudioLines, tone: 'data', label: 'Media' },
    guardrail: { icon: ShieldCheck, tone: 'neutral', label: 'Guardrail' },
    scorer: { icon: Gauge, tone: 'neutral', label: 'Scorer' },
    gateway: { icon: Waypoints, tone: 'neutral', label: 'Gateway' },
    workflow: { icon: Workflow, tone: 'tool', label: 'Workflow' },
    control: { icon: GitBranch, tone: 'tool', label: 'Control' },
    internal: { icon: Box, tone: 'neutral', label: 'Internal' },
    harness: { icon: Package, tone: 'neutral', label: 'Harness' },
}

/** Trace kinds the backend derives (trace.traceKinds) mapped onto categories. */
const TRACE_KIND_CATEGORY: Record<string, SpanCategory> = {
    agent: 'agent',
    workflow: 'workflow',
    sandbox: 'sandbox',
    tool: 'tool',
    retrieval: 'retriever',
    retriever: 'retriever',
    embedding: 'embedding',
    guardrail: 'guardrail',
    browser: 'browser',
}

export type KindStyle = { icon: LucideIcon; tone: KindTone; label: string }

const UNKNOWN: KindStyle = { icon: Activity, tone: 'neutral', label: 'Trace' }

export function kindStyle(category: SpanCategory | undefined): KindStyle {
    return category ? KIND[category] : UNKNOWN
}

/** The colour-key meaning of a span category (tree tile, bar, graph node). */
export function categoryTone(category: SpanCategory): KindTone {
    return KIND[category].tone
}

/** A trace's look: its derived kinds first (they come from every span),
 * then what the root span's name says, else a plain trace. */
export function traceKindStyle(name: string | undefined, kinds: readonly string[] = []): KindStyle {
    for (const kind of kinds) {
        const category = TRACE_KIND_CATEGORY[kind.toLowerCase()]
        if (category) return KIND[category]
    }
    return kindStyle(categoryFromSpanName(name))
}
