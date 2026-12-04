/**
 * One icon and one tone per kind of trace or span, from a short palette:
 * model work in the brand violet, tools and actions in amber, data in teal,
 * checks in green, and plumbing in neutral grey. Five tones instead of a hue
 * per category, so a list reads by family at a glance and nothing shouts.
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
import { categoryFromSpanName, type SpanCategory } from './traces-common'

export type KindTone = 'model' | 'action' | 'data' | 'check' | 'plain'

/** Icon slot classes per tone: a faint tinted square, the glyph in the tone. */
export const TONE_CLASS: Record<KindTone, string> = {
    model: 'bg-brand-secondary-500/14 text-brand-secondary-300 light:text-brand-secondary-600',
    action: 'bg-amber-400/12 text-amber-300 light:bg-amber-500/14 light:text-amber-700',
    data: 'bg-teal-400/12 text-teal-300 light:bg-teal-500/14 light:text-teal-700',
    check: 'bg-emerald-400/12 text-emerald-300 light:bg-emerald-500/14 light:text-emerald-700',
    plain: 'bg-[var(--es-control-bg)] text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge)]',
}

/** Waterfall bar fill per tone: the tile's hue, solid enough to read at a glance. */
export const BAR_TONE_CLASS: Record<KindTone, string> = {
    model: 'bg-brand-secondary-400/70 light:bg-brand-secondary-500/60',
    action: 'bg-amber-400/60 light:bg-amber-500/60',
    data: 'bg-teal-400/60 light:bg-teal-500/60',
    check: 'bg-emerald-400/60 light:bg-emerald-500/60',
    plain: 'bg-brand-main-400/55 light:bg-brand-main-400/45',
}

const KIND: Record<SpanCategory, { icon: LucideIcon; tone: KindTone; label: string }> = {
    provider: { icon: Sparkles, tone: 'model', label: 'LLM' },
    agent: { icon: Bot, tone: 'model', label: 'Agent' },
    embedding: { icon: Binary, tone: 'model', label: 'Embedding' },
    tool: { icon: Wrench, tone: 'action', label: 'Tool' },
    tool_loop: { icon: Repeat, tone: 'action', label: 'Tool loop' },
    function: { icon: Braces, tone: 'action', label: 'Function' },
    sandbox: { icon: SquareTerminal, tone: 'action', label: 'Sandbox' },
    browser: { icon: Globe, tone: 'action', label: 'Browser' },
    computer: { icon: Monitor, tone: 'action', label: 'Computer' },
    http: { icon: ArrowLeftRight, tone: 'action', label: 'HTTP' },
    integration: { icon: Plug, tone: 'action', label: 'Integration' },
    retriever: { icon: Search, tone: 'data', label: 'Retrieval' },
    cache: { icon: DatabaseZap, tone: 'data', label: 'Cache' },
    media: { icon: AudioLines, tone: 'data', label: 'Media' },
    guardrail: { icon: ShieldCheck, tone: 'check', label: 'Guardrail' },
    scorer: { icon: Gauge, tone: 'check', label: 'Scorer' },
    gateway: { icon: Waypoints, tone: 'plain', label: 'Gateway' },
    workflow: { icon: Workflow, tone: 'plain', label: 'Workflow' },
    control: { icon: GitBranch, tone: 'plain', label: 'Control' },
    internal: { icon: Box, tone: 'plain', label: 'Internal' },
    harness: { icon: Package, tone: 'plain', label: 'Harness' },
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

const UNKNOWN: KindStyle = { icon: Activity, tone: 'plain', label: 'Trace' }

export function kindStyle(category: SpanCategory | undefined): KindStyle {
    return category ? KIND[category] : UNKNOWN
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
