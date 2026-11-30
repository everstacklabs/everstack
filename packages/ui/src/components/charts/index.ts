/**
 * Everstack branded ECharts core. Apps import from here, never from `echarts`.
 *
 *   import { EChart, brandTooltip, timeAxis, BRAND_PALETTE } from '@everstack/ui'
 */
export { EChart, exportChartPng, useChartMode } from './echart.js'
export type { EChartProps, EChartsInstance, ZoomRange } from './echart.js'
export { brandTooltip, TOOLTIP_HIDDEN_PREFIX } from './tooltip.js'
export type { BrandTooltipOptions, TipRow } from './tooltip.js'
export {
    BRAND_PALETTE,
    SEMANTIC,
    AXIS,
    EVERSTACK_THEME,
    EVERSTACK_THEME_LIGHT,
    brandPalette,
    semantic,
    chartMode,
    ensureTheme,
} from './theme.js'
export type { ChartMode } from './theme.js'
export {
    baseGrid,
    timeAxis,
    categoryAxis,
    valueAxis,
    areaGradient,
    insideZoom,
    withAlpha,
    bucketAxis,
    sparkline,
    viewportTooltipPosition,
    SPARKLINE_BRIDGE,
} from './presets.js'
export {
    bucketTicks,
    bucketIndexAt,
    formatBucketRange,
    formatBucketDay,
    formatBucketTime,
} from './buckets.js'
export type { BucketTick, BucketFormatOptions } from './buckets.js'
export { echarts } from './core.js'
