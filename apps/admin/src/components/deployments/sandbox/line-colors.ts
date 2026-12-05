/**
 * Colours for the start line, per character, so the values that are buttons
 * can carry the same colour as the text around them. The line sits on the
 * page, not in a dark code block, so both palettes follow the theme.
 *
 * The SDK calls go through the app's Shiki highlighter: catppuccin-mocha on
 * dark, its light sibling catppuccin-latte on light. The evs command is
 * coloured here with the terminal's own tokens (--term-*, styles.css), which
 * have a value per theme: Shiki's shell grammar paints every argument as a
 * string, which reads as one green line.
 */
import { useEffect, useState, useSyncExternalStore } from 'react'
import { highlightColors } from '@/lib/shiki'

export type LineLang = 'cli' | 'node' | 'python' | 'go'
export type LineMode = 'dark' | 'light'

const SHIKI_LANG: Record<Exclude<LineLang, 'cli'>, string> = { node: 'typescript', python: 'python', go: 'go' }

const COMMAND = 'var(--term-blue)' // the program
const FLAG = 'var(--term-cyan)' // --flags
const NUMBER = 'var(--term-yellow)'
const VALUE = 'var(--term-green)' // words given to a flag
const TEXT = 'var(--term-fg)' // subcommands

/** A word of a command: a run of characters, or of quoted stretches, without a break. */
const WORD = /(?:'[^']*'|[^\s'])+/g

/** `evs sandbox create --cpu 1 --template ubuntu`, coloured word by word. */
export function cliColors(text: string): (string | undefined)[] {
  const colors = new Array<string | undefined>(text.length).fill(undefined)
  let index = 0
  let afterFlag = false
  for (const match of text.matchAll(WORD)) {
    const word = match[0]
    const at = match.index ?? 0
    const color: string =
      index === 0
        ? COMMAND
        : word.startsWith('-') && !/^-?\d/.test(word)
          ? FLAG
          : /^-?\d+(\.\d+)?$/.test(word)
            ? NUMBER
            : afterFlag
              ? VALUE
              : TEXT
    colors.fill(color, at, at + word.length)
    afterFlag = color === FLAG
    index += 1
  }
  return colors
}

const readMode = (): LineMode => (document.documentElement.getAttribute('data-theme') === 'light' ? 'light' : 'dark')

function watchMode(changed: () => void) {
  const observer = new MutationObserver(changed)
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme', 'class'] })
  return () => observer.disconnect()
}

/** Whether the app is light or dark right now; follows the switch. */
export function useLineMode(): LineMode {
  return useSyncExternalStore(watchMode, readMode, () => 'dark')
}

/**
 * The colours for `text` in `lang`, or null until they are ready (and when
 * highlighting fails), in which case the line shows in its plain colour.
 */
export function useLineColors(text: string, lang: LineLang): (string | undefined)[] | null {
  const mode = useLineMode()
  const [shiki, setShiki] = useState<{ key: string; colors: (string | undefined)[] } | null>(null)
  const key = `${lang}\n${mode}\n${text}`

  useEffect(() => {
    if (lang === 'cli') return
    let live = true
    void highlightColors(text, SHIKI_LANG[lang], mode).then((colors) => {
      if (live && colors) setShiki({ key, colors })
    })
    return () => {
      live = false
    }
  }, [key, lang, mode, text])

  if (lang === 'cli') return cliColors(text)
  // While a changed value is highlighted, the last colours of the same
  // language and theme stand in for a frame rather than the code flashing
  // plain. They are only used where they still fit the text.
  return shiki?.key.startsWith(`${lang}\n${mode}\n`) ? shiki.colors : null
}
