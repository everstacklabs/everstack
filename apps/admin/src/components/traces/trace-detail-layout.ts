/**
 * Measurements shared by every part of the trace detail overlay, so the
 * header, the title, the stat strip, both panes and the span tree all start
 * on the same x and every tree row is the same height as its waterfall bar.
 * Applied through `style` (not Tailwind classes) so one number moves them all.
 */

/** Left and right inset of every block in the overlay, and of each pane. */
export const DETAIL_GUTTER = 20

/** One span row: the tree cell and its waterfall lane share this height. */
export const SPAN_ROW_H = 32

/** Width of the span name column; the waterfall lane takes the rest. */
export const SPAN_NAME_COL = 264

/** Horizontal step per depth level; also the width of the chevron slot. */
export const SPAN_INDENT = 16

/** Height of the waterfall bar inside a row. */
export const SPAN_BAR_H = 10

/** Height of the bar above the tree (view switch, find, collapse). */
export const PANE_BAR_H = 44

/** Height of the time ruler above the span rows. */
export const RULER_H = 26

/**
 * The one left (and right) edge of the right-hand pane: section headers, the
 * metrics card, message cards and tab panels all start on it.
 */
export const PANE_PAD = { paddingLeft: DETAIL_GUTTER, paddingRight: DETAIL_GUTTER } as const
