/**
 * The Everstack ECharts theme.
 *
 * Brand colours live as oklch CSS custom properties in
 * `@everstack/tailwind-config/shared-styles.css`. Canvas (which ECharts renders
 * to) cannot read `var(--x)`, so we resolve the tokens at runtime via
 * `getComputedStyle` once, build an ECharts theme JSON from them, and register
 * it under the name `everstack-dark`. Hardcoded oklch fallbacks keep it correct
 * during SSR / before the stylesheet is applied and mirror the authored values.
 *
 * This is the single source of truth for chart colour, axis, grid, tick and
 * tooltip styling. Call sites pass *data*, never styling.
 */
import { echarts } from './core.js'

export const EVERSTACK_THEME = 'everstack-dark'

/** Authored oklch values from shared-styles.css — fallback when DOM is absent. */
const FALLBACK: Record<string, string> = {
    '--color-brand-main-400': 'oklch(0.3988 0.0245 269.7803)',
    '--color-brand-main-500': 'oklch(0.2785 0.0309 268.4584)',
    '--color-brand-main-600': 'oklch(0.254 0.0253 271.2464)',
    '--color-brand-main-700': 'oklch(0.2313 0.0203 267.7859)',
    '--color-brand-main-800': 'oklch(0.2091 0.0147 266.8769)',
    '--color-brand-main-900': 'oklch(0.1823 0.0107 268.1014)',
    '--color-brand-main-950': 'oklch(0.1456 0.0088 273.8726)',
    '--color-brand-secondary-400': 'oklch(0.694 0.158 287.83)',
    '--color-brand-secondary-500': 'oklch(0.622 0.197 286.55)',
    '--color-brand-secondary-600': 'oklch(0.545 0.239 284.39)',
}

function token(name: string): string {
    if (typeof document !== 'undefined') {
        const v = getComputedStyle(document.documentElement)
            .getPropertyValue(name)
            .trim()
        if (v) return v
    }
    return FALLBACK[name] ?? '#ffffff'
}

/**
 * Brand-leaning multi-series palette. Series carry meaning by label first;
 * colour is a secondary cue. Mirrors the muted, distinct hues used across the
 * trace-detail viz (`trace-viz.ts`) and the old metric-multi-chart palette so
 * nothing reads like a rainbow. Index 0 is the brand accent.
 */
export const BRAND_PALETTE = [
    '#826cf5', // brand purple (accent)
    '#22d3ee', // cyan
    '#34d399', // emerald
    '#fbbf24', // amber
    '#fb7185', // rose
    '#a78bfa', // violet
    '#60a5fa', // blue
    '#e879f9', // fuchsia
] as const

/** Semantic colours that mean something (error/success/etc). */
export const SEMANTIC = {
    success: '#34d399',
    error: '#fb7185',
    warning: '#fbbf24',
    info: '#826cf5',
    neutral: 'rgba(255,255,255,0.45)',
} as const

/** Shared low-opacity-on-dark constants, matched to the old recharts styling. */
export const AXIS = {
    grid: 'rgba(255,255,255,0.06)',
    axisLine: 'rgba(255,255,255,0.1)',
    label: 'rgba(255,255,255,0.4)',
    crosshair: 'rgba(255,255,255,0.25)',
    fontFamily:
        'ui-sans-serif, system-ui, -apple-system, "Segoe UI", Roboto, sans-serif',
    monoFamily:
        'ui-monospace, SFMono-Regular, "SF Mono", Menlo, Consolas, monospace',
} as const

let registered = false

/**
 * Idempotently register the `everstack-dark` theme. Called by the EChart
 * wrapper on first mount (client-side, after the stylesheet exists). Safe to
 * call repeatedly.
 */
export function ensureTheme(): string {
    if (registered) return EVERSTACK_THEME

    const accent = token('--color-brand-secondary-600')
    const grid = AXIS.grid
    const label = AXIS.label

    const axisCommon = {
        axisLine: { show: true, lineStyle: { color: AXIS.axisLine } },
        axisTick: { show: false },
        axisLabel: {
            color: label,
            fontSize: 11,
            fontFamily: AXIS.fontFamily,
        },
        splitLine: { show: true, lineStyle: { color: grid, type: 'dashed' } },
    }

    echarts.registerTheme(EVERSTACK_THEME, {
        color: [...BRAND_PALETTE],
        backgroundColor: 'transparent',
        textStyle: { fontFamily: AXIS.fontFamily, color: label },
        title: {
            textStyle: { color: 'rgba(255,255,255,0.85)', fontSize: 12 },
        },
        grid: {
            left: 8,
            right: 8,
            top: 16,
            bottom: 8,
            containLabel: true,
            borderColor: grid,
        },
        categoryAxis: { ...axisCommon, splitLine: { show: false } },
        valueAxis: { ...axisCommon, axisLine: { show: false } },
        timeAxis: axisCommon,
        logAxis: axisCommon,
        legend: {
            textStyle: { color: 'rgba(255,255,255,0.7)', fontSize: 11 },
            inactiveColor: 'rgba(255,255,255,0.25)',
            icon: 'circle',
            itemWidth: 8,
            itemHeight: 8,
        },
        line: {
            symbol: 'none',
            smooth: false,
            lineStyle: { width: 1.75 },
        },
        bar: {
            itemStyle: { borderRadius: [2, 2, 0, 0] },
        },
        scatter: { symbolSize: 7 },
        dataZoom: [
            {
                fillerColor: 'rgba(130,108,245,0.15)',
                borderColor: 'transparent',
                handleStyle: { color: accent },
                moveHandleStyle: { color: accent },
                dataBackground: {
                    lineStyle: { color: 'rgba(255,255,255,0.12)' },
                    areaStyle: { color: 'rgba(255,255,255,0.04)' },
                },
                textStyle: { color: label },
            },
        ],
    })

    registered = true
    return EVERSTACK_THEME
}
