// Where everything sits on the map. Two drawings of the same graph:
//   wide: callers on the left, the gateway in the middle, providers on the
//         right, sandboxes and agents underneath. For a desktop pane.
//   tall: the same graph top to bottom, for a phone or a narrow column.
// Nodes are placed in the map's own coordinates and the whole drawing is
// scaled to fit, so a moment can talk about "the route wire" without
// knowing which drawing is on screen.
import type { TrackId } from '@/lib/onboarding-map/progress'

export type LayoutId = 'wide' | 'tall'

export interface Rect {
  x: number
  y: number
  w: number
  h: number
}

export type WireId =
  | 'route'
  | 'trace'
  | 'mcp'
  | 'sand'
  | 'agent'
  | 'hook'
  | 'out'
  | `p${number}`

export interface MapLayout {
  id: LayoutId
  width: number
  height: number
  title: Rect | null
  cc: Rect
  app: Rect
  gw: Rect
  sand: Rect
  agent: Rect
  // Height of the sandbox node once it shows a terminal line.
  sandOpenH: number
  // One slot per provider row; null hides that row in this drawing.
  providers: (Rect | null)[]
  hots: Record<TrackId, Rect>
  // SVG path data; a missing wire is simply not drawn.
  wires: Partial<Record<WireId, string>>
  hookChip: { x: number; y: number } | null
  // Where something from outside the map flies in from, and out to.
  outside: { x: number; y: number }
  away: { x: number; y: number }
}

export const PROVIDER_ROWS = 5

// The gateway sits far enough right of the callers that the track pills
// between them clear the ring drawn around a node the open step watches.
const G = { x: 396, y: 124, w: 292, h: 230 }
const PY = [124, 180, 236, 292, 348]
const PX = 816

const wideProviderWire = (i: number) =>
  `M${G.x + G.w} ${G.y + G.h / 2} C ${G.x + G.w + 80} ${G.y + G.h / 2}, ${PX - 76} ${PY[i] + 20}, ${PX} ${PY[i] + 20}`

export const WIDE: MapLayout = {
  id: 'wide',
  width: 1016,
  height: 570,
  title: { x: 0, y: 0, w: 420, h: 96 },
  cc: { x: 10, y: 102, w: 200, h: 58 },
  app: { x: 10, y: 186, w: 200, h: 130 },
  gw: G,
  sand: { x: 350, y: 444, w: 190, h: 74 },
  agent: { x: 555, y: 444, w: 190, h: 74 },
  sandOpenH: 118,
  providers: PY.map((y) => ({ x: PX, y, w: 200, h: 40 })),
  hots: {
    route: { x: 222, y: 200, w: 0, h: 28 },
    trace: { x: 222, y: 296, w: 0, h: 28 },
    sand: { x: 350, y: 406, w: 0, h: 28 },
    agent: { x: 555, y: 406, w: 0, h: 28 },
  },
  wires: {
    route: `M210 236 L${G.x} 236`,
    trace: `M210 274 C 290 274, 310 304, ${G.x} 304`,
    mcp: `M210 131 C 300 131, 310 174, ${G.x} 174`,
    sand: `M445 ${G.y + G.h} L445 444`,
    agent: `M650 ${G.y + G.h} L650 444`,
    hook: 'M960 481 L745 481',
    out: 'M-70 251 L10 251',
    ...Object.fromEntries(PY.map((_, i) => [`p${i}`, wideProviderWire(i)])),
  },
  hookChip: { x: 770, y: 490 },
  outside: { x: -60, y: 290 },
  away: { x: 980, y: 20 },
}

// Three provider chips in the tall drawing: the first two and "more".
const TALL_PROVIDER_X: (number | null)[] = [0, 123, null, null, 246]
const TALL_PROVIDER_Y = 316

const tallProviderWire = (x: number) => {
  const cx = x + 56
  return `M179 174 L179 ${TALL_PROVIDER_Y - 34} C 179 ${TALL_PROVIDER_Y - 14}, ${cx} ${TALL_PROVIDER_Y - 20}, ${cx} ${TALL_PROVIDER_Y}`
}

export const TALL: MapLayout = {
  id: 'tall',
  width: 358,
  height: 470,
  title: null,
  cc: { x: 0, y: 0, w: 172, h: 52 },
  app: { x: 186, y: 0, w: 172, h: 52 },
  gw: { x: 0, y: 78, w: 358, h: 96 },
  sand: { x: 0, y: 200, w: 165, h: 58 },
  agent: { x: 193, y: 200, w: 165, h: 58 },
  sandOpenH: 92,
  providers: TALL_PROVIDER_X.map((x) =>
    x === null ? null : { x, y: TALL_PROVIDER_Y, w: 112, h: 36 },
  ),
  hots: {
    // A gap above the first row leaves room for the "Start here" pointer.
    route: { x: 0, y: 392, w: 172, h: 34 },
    trace: { x: 186, y: 392, w: 172, h: 34 },
    sand: { x: 0, y: 434, w: 172, h: 34 },
    agent: { x: 186, y: 434, w: 172, h: 34 },
  },
  wires: {
    mcp: 'M86 52 L86 78',
    route: 'M240 52 L240 78',
    trace: 'M304 52 L304 78',
    sand: 'M82 174 L82 200',
    agent: 'M276 174 L276 200',
    out: 'M240 -30 L240 0',
    ...Object.fromEntries(
      TALL_PROVIDER_X.flatMap((x, i) => (x === null ? [] : [[`p${i}`, tallProviderWire(x)]])),
    ),
  },
  hookChip: null,
  outside: { x: 179, y: -40 },
  away: { x: 330, y: -30 },
}

export const LAYOUTS: Record<LayoutId, MapLayout> = { wide: WIDE, tall: TALL }

// ── Fitting the drawing to the pane ──────────────────────────────────────

export type MapMode = 'docked' | 'stacked'

export const RAIL_WIDTH = 400
const RAIL_GUTTER = 12
// Below this the wide drawing's labels stop being readable.
const MIN_WIDE_SCALE = 0.7
const DOCKED_MIN_WIDTH = 960

export interface Fit {
  mode: MapMode
  layout: LayoutId
  scale: number
  // Top-left of the drawing inside the stage.
  x: number
  y: number
  // Stacked only: the height the stage needs.
  stageHeight: number
}

export function fitMap(width: number, height: number, railOpen: boolean): Fit {
  if (width >= DOCKED_MIN_WIDTH && height >= 480) {
    const left = railOpen ? RAIL_WIDTH + RAIL_GUTTER * 2 : 0
    const availW = width - left - 48
    // Leave the top band for the progress strip.
    const top = 64
    const availH = height - top - 32
    const wideScale = Math.min(1, availW / WIDE.width, availH / WIDE.height)
    const layout: LayoutId = wideScale >= MIN_WIDE_SCALE ? 'wide' : 'tall'
    const L = LAYOUTS[layout]
    const scale =
      layout === 'wide' ? wideScale : Math.min(1.35, availW / L.width, availH / L.height)
    return {
      mode: 'docked',
      layout,
      scale,
      x: left + 24 + (availW - L.width * scale) / 2,
      y: top + Math.max(0, (availH - L.height * scale) / 2) * 0.6,
      stageHeight: height,
    }
  }
  const availW = Math.max(0, width - 32)
  const wideScale = Math.min(1, availW / WIDE.width)
  const layout: LayoutId = wideScale >= MIN_WIDE_SCALE ? 'wide' : 'tall'
  const L = LAYOUTS[layout]
  const scale = layout === 'wide' ? wideScale : Math.min(1.2, availW / L.width)
  return {
    mode: 'stacked',
    layout,
    scale,
    x: (availW - L.width * scale) / 2,
    y: 0,
    stageHeight: L.height * scale,
  }
}
