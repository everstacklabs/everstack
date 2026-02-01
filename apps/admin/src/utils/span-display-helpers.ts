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
 * Color scheme for each span category
 * Uses Tailwind color classes with opacity variants
 */
export const categoryColors: Record<SpanCategory, { bg: string; text: string; border: string }> = {
    gateway: {
        bg: 'bg-blue-500/20',
        text: 'text-blue-400',
        border: 'border-blue-500/30',
    },
    provider: {
        bg: 'bg-purple-500/20',
        text: 'text-purple-400',
        border: 'border-purple-500/30',
    },
    cache: {
        bg: 'bg-emerald-500/20',
        text: 'text-emerald-400',
        border: 'border-emerald-500/30',
    },
    function: {
        bg: 'bg-orange-500/20',
        text: 'text-orange-400',
        border: 'border-orange-500/30',
    },
    tool_loop: {
        bg: 'bg-cyan-500/20',
        text: 'text-cyan-400',
        border: 'border-cyan-500/30',
    },
    internal: {
        bg: 'bg-gray-500/20',
        text: 'text-gray-400',
        border: 'border-gray-500/30',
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
 * Timeline bar colors for each category (hex values for inline styles)
 */
export const categoryTimelineColors: Record<SpanCategory, { fill: string; border: string }> = {
    gateway: {
        fill: '#3b82f6',   // blue-500
        border: '#60a5fa', // blue-400
    },
    provider: {
        fill: '#a855f7',   // purple-500
        border: '#c084fc', // purple-400
    },
    cache: {
        fill: '#10b981',   // emerald-500
        border: '#34d399', // emerald-400
    },
    function: {
        fill: '#f97316',   // orange-500
        border: '#fb923c', // orange-400
    },
    tool_loop: {
        fill: '#06b6d4',   // cyan-500
        border: '#22d3ee', // cyan-400
    },
    internal: {
        fill: '#6b7280',   // gray-500
        border: '#9ca3af', // gray-400
    },
}
