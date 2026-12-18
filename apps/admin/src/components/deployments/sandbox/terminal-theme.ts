import type { ITheme } from '@xterm/xterm'

// The sandbox terminal's palette comes from the --term-* tokens in
// styles/styles.css, which map onto the app's light and dark themes. xterm
// needs concrete colours, not var() / oklch() / color-mix(), so they are
// resolved to sRGB here at runtime and re-resolved when the theme flips.

/**
 * Per-glyph fallback chain. Geist Mono (latin) first; then the eza icon font
 * (Private Use Area + ❯), then every other Nerd Font glyph (loaded only when
 * one is printed), then the platform monospace fonts for arrows, ticks and box
 * drawing, then colour emoji. xterm's DOM renderer pads or squeezes any
 * fallback glyph to the cell, so the grid holds whichever font draws it.
 */
export const TERMINAL_FONT_FAMILY = [
  '"Geist Mono"',
  '"Everstack Terminal Symbols"',
  '"Everstack Terminal Symbols Extra"',
  'ui-monospace',
  'Menlo',
  'Consolas',
  '"DejaVu Sans Mono"',
  '"Liberation Mono"',
  '"Apple Color Emoji"',
  '"Segoe UI Emoji"',
  '"Noto Color Emoji"',
  'monospace',
].join(', ')

/**
 * The 256-colour slot the shell prompt paints its band with
 * (internal/sandbox/shellprompt/prompt.bash, BandColorIndex). Remapped to the
 * theme's band colour so the band reads faint on both cream and near-black.
 */
const PROMPT_BAND_SLOT = 234

const ANSI_TOKENS = {
  black: '--term-black',
  red: '--term-red',
  green: '--term-green',
  yellow: '--term-yellow',
  blue: '--term-blue',
  magenta: '--term-magenta',
  cyan: '--term-cyan',
  white: '--term-white',
} as const

type AnsiName = keyof typeof ANSI_TOKENS
type BrightName = `bright${Capitalize<AnsiName>}`

let canvasCtx: CanvasRenderingContext2D | null | undefined

// Any CSS colour the browser understands -> #rrggbb, or rgba() when it is
// translucent. Drawing one pixel converts oklch, color-mix and friends.
function toSrgb(css: string): string | undefined {
  if (canvasCtx === undefined) {
    const canvas = document.createElement('canvas')
    canvas.width = canvas.height = 1
    canvasCtx = canvas.getContext('2d', { willReadFrequently: true })
  }
  const ctx = canvasCtx
  if (!ctx || !css) return undefined
  ctx.clearRect(0, 0, 1, 1)
  ctx.fillStyle = '#000'
  ctx.fillStyle = css
  ctx.fillRect(0, 0, 1, 1)
  const [r, g, b, a] = ctx.getImageData(0, 0, 1, 1).data
  if (a < 255) return `rgba(${r}, ${g}, ${b}, ${(a / 255).toFixed(3)})`
  return `#${[r, g, b].map((v) => v.toString(16).padStart(2, '0')).join('')}`
}

/** Resolve the terminal tokens as they apply at `scope` (any element under the themed root). */
export function resolveTerminalTheme(scope: HTMLElement): ITheme {
  const probe = document.createElement('span')
  probe.style.display = 'none'
  scope.appendChild(probe)
  const read = (token: string) => {
    probe.style.color = ''
    probe.style.color = `var(${token})`
    return toSrgb(getComputedStyle(probe).color)
  }
  try {
    const theme: ITheme = {
      background: read('--term-bg'),
      foreground: read('--term-fg'),
      cursor: read('--term-cursor'),
      cursorAccent: read('--term-bg'),
      selectionBackground: read('--term-selection'),
    }
    for (const [name, token] of Object.entries(ANSI_TOKENS) as [
      AnsiName,
      string,
    ][]) {
      const colour = read(token)
      theme[name] = colour
      // Bright variants only differ for black and white; programs that ask
      // for bright red etc. get the same tone (bold no longer brightens).
      const bright =
        `bright${name[0].toUpperCase()}${name.slice(1)}` as BrightName
      theme[bright] = colour
    }
    theme.brightBlack = read('--term-bright-black')
    theme.brightWhite = read('--term-bright-white')

    // extendedAnsi[i] is palette slot 16 + i; unset entries keep xterm's defaults.
    const extended = new Array<string>(PROMPT_BAND_SLOT - 16 + 1)
    const band = read('--term-band')
    if (band) extended[PROMPT_BAND_SLOT - 16] = band
    theme.extendedAnsi = extended
    return theme
  } finally {
    probe.remove()
  }
}

/**
 * Wait (briefly) for the terminal fonts. xterm measures its cell from the
 * font when it opens; measuring the fallback and then swapping to Geist Mono
 * leaves the grid misaligned. A slow or blocked font never holds the shell
 * back for more than `timeoutMs`.
 */
export function loadTerminalFonts(timeoutMs = 3000): Promise<void> {
  if (typeof document === 'undefined' || !document.fonts?.load)
    return Promise.resolve()
  const loads = Promise.all([
    document.fonts.load('400 13px "Geist Mono"'),
    document.fonts.load('700 13px "Geist Mono"'),
    document.fonts.load('400 13px "Everstack Terminal Symbols"', '❯'),
  ]).then(
    () => undefined,
    () => undefined,
  )
  const timeout = new Promise<void>((resolve) => setTimeout(resolve, timeoutMs))
  return Promise.race([loads, timeout])
}

/**
 * Call `onLoaded` whenever a web font finishes loading after the terminal
 * opened: Geist Mono arriving after the load timeout, or the extra symbol
 * font fetched on first use. The terminal must then re-measure its cell and
 * per-glyph widths, which were taken from whatever font stood in.
 */
export function onTerminalFontsLoaded(onLoaded: () => void): () => void {
  const fonts = typeof document === 'undefined' ? undefined : document.fonts
  if (!fonts?.addEventListener) return () => {}
  const handler = (event: FontFaceSetLoadEvent) => {
    if (event.fontfaces.some((f) => TERMINAL_FONT_FAMILY.includes(f.family)))
      onLoaded()
  }
  fonts.addEventListener('loadingdone', handler)
  return () => fonts.removeEventListener('loadingdone', handler)
}
