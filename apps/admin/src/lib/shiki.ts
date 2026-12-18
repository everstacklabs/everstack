/**
 * Shared Shiki highlighter singleton.
 *
 * One highlighter for the whole admin app (Shiki is heavy — creating it more
 * than once loads the engine + theme repeatedly). Languages are loaded lazily
 * on first use and cached. Used by both the agent chat renderer
 * (`agent-markdown.tsx`) and the trace-sheet markdown code blocks.
 */

import type { BundledLanguage, ThemedToken } from 'shiki'

type Highlighter = Awaited<
  ReturnType<(typeof import('shiki'))['createHighlighter']>
>

export const SHIKI_THEME = 'catppuccin-mocha'
/** Its light sibling, for code drawn on a light surface. Loaded on first use. */
export const SHIKI_LIGHT_THEME = 'catppuccin-latte'

let highlighterPromise: Promise<Highlighter> | null = null
const loadedLangs = new Set<string>()
let lightTheme: Promise<boolean> | null = null

function getHighlighter(): Promise<Highlighter> {
  if (!highlighterPromise) {
    highlighterPromise = import('shiki').then((mod) =>
      mod.createHighlighter({ themes: [SHIKI_THEME], langs: [] }),
    )
  }
  return highlighterPromise
}

/** The theme for `mode`; the dark one stands in if the light one will not load. */
async function themeFor(highlighter: Highlighter, mode: 'dark' | 'light'): Promise<string> {
  if (mode !== 'light') return SHIKI_THEME
  lightTheme ??= highlighter.loadTheme(SHIKI_LIGHT_THEME).then(
    () => true,
    () => false,
  )
  return (await lightTheme) ? SHIKI_LIGHT_THEME : SHIKI_THEME
}

/** Ensure a language grammar is loaded; falls back to plaintext on failure. */
async function ensureLanguage(
  highlighter: Highlighter,
  language: string,
): Promise<string> {
  const lang = language.toLowerCase()
  if (loadedLangs.has(lang)) return lang
  try {
    await highlighter.loadLanguage(lang as BundledLanguage)
    loadedLangs.add(lang)
    return lang
  } catch {
    if (!loadedLangs.has('plaintext')) {
      try {
        await highlighter.loadLanguage('plaintext' as BundledLanguage)
        loadedLangs.add('plaintext')
      } catch {
        /* noop */
      }
    }
    return 'plaintext'
  }
}

/**
 * Highlight `code` and return the inner HTML of Shiki's `<code>` (the colored
 * `<span>`s only) plus its className, so callers can inject it into their own
 * `<code>` element and keep their own container styling. Returns null on
 * failure so callers can leave the plain code in place.
 */
export async function highlightCode(
  code: string,
  language: string,
): Promise<{ innerHtml: string; codeClass: string } | null> {
  try {
    const highlighter = await getHighlighter()
    const lang = await ensureLanguage(highlighter, language)
    const html = highlighter.codeToHtml(code, { lang, theme: SHIKI_THEME })
    const temp = document.createElement('div')
    temp.innerHTML = html
    const shikiCode = temp.querySelector('code')
    if (!shikiCode) return null
    return { innerHtml: shikiCode.innerHTML, codeClass: shikiCode.className }
  } catch {
    return null
  }
}

export type CodeTokenizer = (code: string) => ThemedToken[][] | null

/** Load the grammar once, then tokenize the current editor value synchronously.
 * An older async highlight must never replace what the user just typed. */
export async function loadCodeTokenizer(
  language: string,
  mode: 'dark' | 'light',
): Promise<CodeTokenizer | null> {
  try {
    const highlighter = await getHighlighter()
    const [lang, theme] = await Promise.all([ensureLanguage(highlighter, language), themeFor(highlighter, mode)])
    if (lang === 'plaintext' || (mode === 'light' && theme !== SHIKI_LIGHT_THEME)) return null
    return (code) => {
      try {
        return highlighter.codeToTokens(code, { lang: lang as BundledLanguage, theme }).tokens
      } catch {
        return null
      }
    }
  } catch {
    return null
  }
}

/**
 * The colour of each character of `code`, for callers that draw their own
 * spans (a line whose values are buttons, say) but want the same colours as
 * every other code block. `mode` picks the palette for the surface the code
 * sits on: the app's code blocks are dark in both themes, but a line drawn
 * on the page itself has to follow the theme. Null on failure, so the caller
 * keeps plain text.
 */
export async function highlightColors(
  code: string,
  language: string,
  mode: 'dark' | 'light' = 'dark',
): Promise<(string | undefined)[] | null> {
  const tokenize = await loadCodeTokenizer(language, mode)
  const tokens = tokenize?.(code)
  if (!tokens) return null
  const colors = new Array<string | undefined>(code.length).fill(undefined)
  for (const line of tokens) {
    for (const token of line) colors.fill(token.color, token.offset, token.offset + token.content.length)
  }
  return colors
}
