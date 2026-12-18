/**
 * Single source of truth for the trace-detail colour key.
 *
 * One colour per meaning, used everywhere in the trace detail so the tree
 * icons, waterfall bars, span tooltips, Input/Output messages, section badges
 * and the token / cost / score panels all agree:
 *
 *   model    violet  model calls, the assistant, output tokens
 *   user     sky     the user, input
 *   tool     amber   tools, actions, the system prompt
 *   data     teal    retrieval, cache, media, cached tokens
 *   ok       green   finished cleanly
 *   error    rose    failed or cut off
 *   neutral          everything with no meaning to carry
 *
 * Colour carries meaning, so plain labels (ids, model names, types with no
 * category) stay neutral. Add a meaning here before reaching for a new hue in a
 * component; components read these maps and never spell colours themselves.
 * Green and rose are the theme's own success / danger tokens. Every slot carries
 * its `light:` counterpart so the same key reads on the light theme.
 */

export type Meaning = 'model' | 'user' | 'tool' | 'data' | 'ok' | 'error' | 'neutral'

export type MeaningTint = {
    /** Label text and bare icons in the meaning's colour. */
    text: string
    /** Icon tile: faint tinted square, glyph in the meaning's colour. */
    tile: string
    /** Badge / chip fill, paired with `text`. */
    soft: string
    /** Waterfall and proportional-bar fill. */
    bar: string
    /** Legend swatch. */
    dot: string
    /** A message's left accent, drawn by a `before:` pseudo element. */
    rule: string
    /** Hairline border in the meaning's colour. */
    border: string
}

export const meaningTint = {
    model: {
        // No `light:` text step: the shared light guardrail (packages/tailwind-config
        // shared-styles.css) forces every text-brand-secondary-50..700 to 800 with
        // `!important`, so 800 is what renders on light and a declared step would be dead.
        text: 'text-brand-secondary-300',
        tile: 'bg-brand-secondary-500/14 text-brand-secondary-300',
        soft: 'bg-brand-secondary-500/14',
        bar: 'bg-brand-secondary-400/70 light:bg-brand-secondary-500/60',
        dot: 'bg-brand-secondary-400 light:bg-brand-secondary-500',
        rule: 'before:bg-brand-secondary-400/70 light:before:bg-brand-secondary-500/70',
        border: 'border-brand-secondary-500/25',
    },
    user: {
        text: 'text-sky-300 light:text-sky-800',
        tile: 'bg-sky-400/13 text-sky-300 light:bg-sky-500/14 light:text-sky-700',
        soft: 'bg-sky-400/13 light:bg-sky-500/12',
        bar: 'bg-sky-400/60 light:bg-sky-500/60',
        dot: 'bg-sky-400 light:bg-sky-500',
        rule: 'before:bg-sky-400/70 light:before:bg-sky-500/70',
        border: 'border-sky-500/25',
    },
    tool: {
        // `dark:` rather than a bare step on purpose: the shared light guardrail
        // (packages/tailwind-config shared-styles.css) pins `.text-amber-300` to
        // amber-700 with `!important`, which is too faint on the grey tooltip
        // surface. Scoping the 300 step to dark keeps the class out of that rule so
        // `light:text-amber-800` can apply.
        text: 'dark:text-amber-300 light:text-amber-800',
        tile: 'bg-amber-400/12 text-amber-300 light:bg-amber-500/14 light:text-amber-700',
        soft: 'bg-amber-400/12 light:bg-amber-500/12',
        bar: 'bg-amber-400/60 light:bg-amber-500/60',
        dot: 'bg-amber-400 light:bg-amber-500',
        rule: 'before:bg-amber-400/70 light:before:bg-amber-500/70',
        border: 'border-amber-500/25',
    },
    data: {
        text: 'text-teal-300 light:text-teal-800',
        tile: 'bg-teal-400/12 text-teal-300 light:bg-teal-500/14 light:text-teal-700',
        soft: 'bg-teal-400/12 light:bg-teal-500/12',
        bar: 'bg-teal-400/60 light:bg-teal-500/60',
        dot: 'bg-teal-400 light:bg-teal-500',
        rule: 'before:bg-teal-400/70 light:before:bg-teal-500/70',
        border: 'border-teal-500/25',
    },
    ok: {
        text: 'text-success',
        tile: 'bg-success-surface text-success',
        soft: 'bg-success-surface',
        bar: 'bg-success-solid/70',
        dot: 'bg-success-solid',
        rule: 'before:bg-success-solid/70',
        border: 'border-success-border',
    },
    error: {
        text: 'text-danger',
        tile: 'bg-danger-surface text-danger',
        soft: 'bg-danger-surface',
        // Opaque, lifted 40% toward the danger text colour, with a 1px edge in that
        // colour: plain danger-solid is darker than amber at 60%, so a healthy tool bar
        // would outshine a failed span. Mirrored in `meaningHex.*.error`.
        bar: 'bg-[color-mix(in_srgb,var(--color-danger-solid),var(--color-danger)_40%)] shadow-[inset_0_0_0_1px_var(--color-danger)]',
        dot: 'bg-danger-solid',
        rule: 'before:bg-danger-solid/70',
        border: 'border-danger-border',
    },
    neutral: {
        text: 'text-brand-main-300',
        tile: 'bg-[var(--es-control-bg)] text-brand-main-300 shadow-[inset_0_0_0_0.5px_var(--es-edge)]',
        soft: 'bg-[var(--es-control-bg)]',
        bar: 'bg-brand-main-400/55 light:bg-brand-main-400/45',
        dot: 'bg-brand-main-400',
        rule: 'before:bg-[var(--es-edge-strong)]',
        border: 'border-brand-main-500',
    },
} as const satisfies Record<Meaning, MeaningTint>

/** `text + fill` classes for a chip or badge in a meaning's colour. */
export function meaningBadge(m: Meaning): string {
    return `${meaningTint[m].text} ${meaningTint[m].soft}`
}

export type ChartMode = 'dark' | 'light'

/** A gantt bar painted with inline styles: the tree bar's fill, its edge, and the legend dot. */
export type TimelineColor = {
    /** The bar fill, alpha included, so it composites like the tree's `bar` class. */
    fill: string
    /** The bar's 1px edge. Transparent except on errors, where it lifts the bar. */
    border: string
    /** The opaque step, for dots and labels (the `dot` class). */
    solid: string
}

/**
 * The key as raw colours, for the surfaces that paint inline styles (the
 * playground run grid's waterfalls and the gantt). Each value is the computed
 * colour of the palette step the classes above use, per theme, with the bar's
 * opacity baked into the alpha byte: dark bars are the 400 step at 60%
 * (violet 70%), light bars the 500 step at 60%, so a run grid bar composites
 * to the same colour as the trace tree bar of the same kind. Violet, green,
 * rose and the neutral grey are theme tokens that differ per theme; sky,
 * amber and teal are Tailwind's own steps. Measured with getComputedStyle; if
 * a token above changes, re-measure and update these.
 *
 * Errors are the one bar drawn opaque (danger-solid mixed 40% toward the
 * danger text colour) with an edge in that text colour, so a failed span is
 * the highest-contrast bar on the track in both themes, amber included.
 */
export const meaningHex: Record<ChartMode, Record<Meaning, TimelineColor>> = {
    dark: {
        model: { fill: '#998af8b3', border: 'transparent', solid: '#998af8' },
        user: { fill: '#00bcff99', border: 'transparent', solid: '#00bcff' },
        tool: { fill: '#ffb90099', border: 'transparent', solid: '#ffb900' },
        data: { fill: '#00d5be99', border: 'transparent', solid: '#00d5be' },
        ok: { fill: '#55bd7db3', border: 'transparent', solid: '#55bd7d' },
        error: { fill: '#d66c69', border: '#f69b98', solid: '#c04c4a' },
        neutral: { fill: '#4247558c', border: 'transparent', solid: '#424755' },
    },
    light: {
        model: { fill: '#9a85f799', border: 'transparent', solid: '#9a85f7' },
        user: { fill: '#00a6f499', border: 'transparent', solid: '#00a6f4' },
        tool: { fill: '#fe9a0099', border: 'transparent', solid: '#fe9a00' },
        data: { fill: '#00bba799', border: 'transparent', solid: '#00bba7' },
        ok: { fill: '#117555b3', border: 'transparent', solid: '#117555' },
        error: { fill: '#ae4144', border: '#9f393c', solid: '#b8474a' },
        neutral: { fill: '#5d576773', border: 'transparent', solid: '#5d5767' },
    },
}

// ---- message roles ----------------------------------------------------------

/** What each chat role means: the assistant is the model, system prompts and tool results are tools. */
const ROLE_MEANING: Record<string, Meaning> = {
    assistant: 'model',
    model: 'model',
    user: 'user',
    human: 'user',
    system: 'tool',
    developer: 'tool',
    tool: 'tool',
    function: 'tool',
}

export function roleMeaning(role?: string): Meaning {
    return ROLE_MEANING[(role ?? '').toLowerCase()] ?? 'neutral'
}

/** Message-role tints, read from the key. */
export const roleTint = {
    system: meaningTint.tool,
    developer: meaningTint.tool,
    user: meaningTint.user,
    assistant: meaningTint.model,
    tool: meaningTint.tool,
} as const

/** `text + fill` class string for a message-role badge. */
export function roleBadge(role?: string): string {
    return meaningBadge(roleMeaning(role))
}

// ---- finish reasons ---------------------------------------------------------

/** Finish reasons that mean the model ended its turn on its own terms. */
const CLEAN_FINISH = new Set([
    'stop',
    'end_turn',
    'stop_sequence',
    'tool_calls',
    'tool_use',
    'function_call',
    'eos',
    'complete',
    'completed',
])

/** Finish reasons that mean the reply was cut off, filtered or failed. */
const CUT_FINISH = new Set([
    'length',
    'max_tokens',
    'max_output_tokens',
    'model_length',
    'content_filter',
    'safety',
    'recitation',
    'blocklist',
    'prohibited_content',
    'spii',
    'malformed_function_call',
    'refusal',
    'incomplete',
    'error',
])

/** Green for a clean stop, rose when cut off or errored, neutral when unknown. */
export function finishMeaning(reason?: string): Meaning {
    const r = (reason ?? '').trim().toLowerCase()
    if (CLEAN_FINISH.has(r)) return 'ok'
    if (CUT_FINISH.has(r)) return 'error'
    return 'neutral'
}

// ---- token, cost and score panels -------------------------------------------

export type VizTint = {
    /** Proportional-bar fill. */
    bar: string
    /** Legend swatch. */
    dot: string
    /** Value text. */
    text: string
}

/**
 * Tokens follow the key: input is what the user sent (sky), output is what the
 * model wrote (violet), cached prompt tokens come from the cache (teal, data).
 * Reasoning and audio output are model output too, so they are softer
 * violets rather than new hues (teal already means cached on the same panel).
 */
export const tokenTint = {
    input: meaningTint.user,
    output: meaningTint.model,
    cached: meaningTint.data,
    reasoning: {
        bar: 'bg-brand-secondary-400/35 light:bg-brand-secondary-500/30',
        dot: 'bg-brand-secondary-400/45 light:bg-brand-secondary-500/40',
        text: meaningTint.model.text,
    },
    audio: {
        // Between reasoning (35%) and text (70%) so the three output series stay apart.
        bar: 'bg-brand-secondary-400/50 light:bg-brand-secondary-500/45',
        dot: 'bg-brand-secondary-400/65 light:bg-brand-secondary-500/60',
        text: meaningTint.model.text,
    },
} as const satisfies Record<string, VizTint>

/** Neutral track behind every proportional bar. */
export const vizTrack = 'bg-brand-main-700/70'

/**
 * Cost is spent on model calls, so its bars take the model colour. Length
 * carries the value; the top row gets the full-strength fill.
 */
export const costBar = 'bg-brand-secondary-400/45 light:bg-brand-secondary-500/40'
export const costBarTop = meaningTint.model.bar

/** Per-span cost chip. */
export const costBadgeCls = `${meaningTint.model.text} ${meaningTint.model.soft} ${meaningTint.model.border}`

/**
 * Status colours for timeline bars drawn with inline fills (the playground run
 * grid, the gantt): the key's own ok / error / neutral, so there is one error
 * red for bars whether they are drawn with classes or inline styles.
 */
export const timelineStatusColors: Record<ChartMode, Record<'OK' | 'ERROR' | 'UNSET', TimelineColor>> = {
    dark: { OK: meaningHex.dark.ok, ERROR: meaningHex.dark.error, UNSET: meaningHex.dark.neutral },
    light: { OK: meaningHex.light.ok, ERROR: meaningHex.light.error, UNSET: meaningHex.light.neutral },
}

/**
 * Semantic status tints. Colour here means something (error / warning / pass)
 * and earns its place; plain metadata labels should use `neutral` so colour
 * stays a signal, not decoration.
 */
export type StatusTint = {
    text: string
    bg: string
    border: string
    /** Solid-ish fill for a status bar. */
    bar: string
    /** Legend / inline swatch. */
    dot: string
}

export const statusTint = {
    error: {
        text: 'text-danger',
        bg: 'bg-danger-surface',
        border: 'border-danger-border',
        bar: 'bg-danger-solid/70',
        dot: 'bg-danger-solid/70',
    },
    warning: {
        text: 'text-warning',
        bg: 'bg-warning-surface',
        border: 'border-warning-border',
        bar: 'bg-warning-solid/70',
        dot: 'bg-warning-solid/70',
    },
    success: {
        text: 'text-success',
        bg: 'bg-success-surface',
        border: 'border-success-border',
        bar: 'bg-success-solid/70',
        dot: 'bg-success-solid/70',
    },
    /** Selection and "served by" accents: the brand violet, the model colour. */
    info: {
        text: meaningTint.model.text,
        bg: 'bg-brand-secondary-500/10',
        border: meaningTint.model.border,
        bar: 'bg-brand-secondary-500/70',
        dot: meaningTint.model.dot,
    },
    neutral: {
        text: 'text-zinc-300 light:text-zinc-700',
        bg: 'bg-brand-main-600/30',
        border: 'border-brand-main-500',
        bar: 'bg-brand-main-400',
        dot: 'bg-zinc-400/60 light:bg-zinc-500/60',
    },
} as const satisfies Record<string, StatusTint>

export type StatusKey = keyof typeof statusTint

/** `text bg border` class string for a status badge. */
export function statusBadge(s: StatusKey): string {
    const t = statusTint[s]
    return `${t.text} ${t.bg} ${t.border}`
}

/** Quality colour for a 0 to 1 score bar: pass / borderline / fail. */
export function scoreBarClass(value01: number): string {
    if (value01 >= 0.7) return statusTint.success.bar
    if (value01 >= 0.4) return statusTint.warning.bar
    return statusTint.error.bar
}
