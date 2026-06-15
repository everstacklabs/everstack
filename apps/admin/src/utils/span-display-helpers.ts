/**
 * Category-based styling helpers for trace visualization
 * Provides consistent icons and colors for each span category
 */

import {
    Zap,
    Database,
    Box,
    Layers,
    Activity,
    RefreshCw,
    type LucideIcon,
} from 'lucide-react'
import type { SpanCategory } from './traces-common'

/**
 * Icon mapping for each span category
 */
export const categoryIcons: Record<SpanCategory, LucideIcon> = {
    gateway: Layers,
    provider: Zap,
    internal: Activity,
    cache: Database,
    function: Box,
    tool_loop: RefreshCw,
}

/**
 * Color scheme for each span category (tree badges).
 *
 * Muted, brand-leaning family — provider (the LLM call) gets the indigo accent;
 * the rest stay in a tight cool-plus-one-warm set so the trace tree reads as
 * harmonised rather than a rainbow. Mirrors the timeline-bar hex map below and
 * the `trace-viz` tints used across the detail panel.
 */
export const categoryColors: Record<SpanCategory, { bg: string; text: string; border: string }> = {
    gateway: {
        bg: 'bg-teal-500/15',
        text: 'text-teal-300',
        border: 'border-teal-500/25',
    },
    provider: {
        bg: 'bg-indigo-500/15',
        text: 'text-indigo-300',
        border: 'border-indigo-500/25',
    },
    cache: {
        bg: 'bg-amber-500/15',
        text: 'text-amber-300',
        border: 'border-amber-500/25',
    },
    function: {
        bg: 'bg-violet-500/15',
        text: 'text-violet-300',
        border: 'border-violet-500/25',
    },
    tool_loop: {
        bg: 'bg-sky-500/15',
        text: 'text-sky-300',
        border: 'border-sky-500/25',
    },
    internal: {
        bg: 'bg-slate-500/15',
        text: 'text-slate-300',
        border: 'border-slate-500/25',
    },
}

/**
 * Get a human-readable label for each category
 */
export const categoryLabels: Record<SpanCategory, string> = {
    gateway: 'Gateway',
    provider: 'Provider',
    internal: 'Internal',
    cache: 'Cache',
    function: 'Function',
    tool_loop: 'Tool Loop',
}

/**
 * Timeline (gantt) bar colors per category — muted hex for inline styles,
 * desaturated versions of the badge hues above so a bar and its tree badge read
 * as the same category.
 */
export const categoryTimelineColors: Record<SpanCategory, { fill: string; border: string }> = {
    gateway: {
        fill: '#3a9d92',   // muted teal
        border: '#5bbdb0',
    },
    provider: {
        fill: '#6c70c9',   // muted indigo (primary span)
        border: '#8e92dd',
    },
    cache: {
        fill: '#bf9350',   // muted amber
        border: '#d6ad68',
    },
    function: {
        fill: '#8f73d1',   // muted violet
        border: '#ab93e1',
    },
    tool_loop: {
        fill: '#4f93c4',   // muted sky
        border: '#6fb0db',
    },
    internal: {
        fill: '#647488',   // slate
        border: '#93a3b6',
    },
}
