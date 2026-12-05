/**
 * Colours for the start line, per character, so the values that are buttons
 * can carry the same colour as the text around them. The SDK calls go through
 * the app's Shiki highlighter (catppuccin-mocha, like every other code block).
 * The evs command is coloured here: Shiki's shell grammar paints every argument
 * as a string, which reads as one green line.
 */
import { useEffect, useState } from 'react'
import { highlightColors } from '@/lib/shiki'

export type LineLang = 'cli' | 'node' | 'python' | 'go'

const SHIKI_LANG: Record<Exclude<LineLang, 'cli'>, string> = { node: 'typescript', python: 'python', go: 'go' }

// catppuccin-mocha, the palette lib/shiki.ts renders with.
const COMMAND = '#89B4FA' // blue: the program
const FLAG = '#94E2D5' // teal: --flags
const NUMBER = '#FAB387' // peach
const VALUE = '#A6E3A1' // green: words given to a flag
const TEXT = '#CDD6F4' // subcommands

/** `evs sandbox create --cpu 1 --template ubuntu`, coloured word by word. */
export function cliColors(text: string): (string | undefined)[] {
  const colors = new Array<string | undefined>(text.length).fill(undefined)
  let index = 0
  let afterFlag = false
  for (const match of text.matchAll(/\S+/g)) {
    const word = match[0]
    const at = match.index ?? 0
    const color =
      index === 0
        ? COMMAND
        : word.startsWith('-')
          ? FLAG
          : /^\d+(\.\d+)?$/.test(word)
            ? NUMBER
            : afterFlag
              ? VALUE
              : TEXT
    colors.fill(color, at, at + word.length)
    afterFlag = word.startsWith('-')
    index += 1
  }
  return colors
}

/**
 * The colours for `text` in `lang`, or null until they are ready (and when
 * highlighting fails), in which case the line shows in its plain colour.
 */
export function useLineColors(text: string, lang: LineLang): (string | undefined)[] | null {
  const [shiki, setShiki] = useState<{ key: string; colors: (string | undefined)[] } | null>(null)
  const key = `${lang}\n${text}`

  useEffect(() => {
    if (lang === 'cli') return
    let live = true
    void highlightColors(text, SHIKI_LANG[lang]).then((colors) => {
      if (live && colors) setShiki({ key, colors })
    })
    return () => {
      live = false
    }
  }, [key, lang, text])

  if (lang === 'cli') return cliColors(text)
  // While a changed value is highlighted, the last colours of the same
  // language stand in for a frame rather than the code flashing plain.
  return shiki?.key.startsWith(`${lang}\n`) ? shiki.colors : null
}
