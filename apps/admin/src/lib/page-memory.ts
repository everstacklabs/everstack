/**
 * Per page, per browser memory of how a page was last left: its view, its
 * time range, its filters. Opening the page again without those in the URL
 * restores them; a URL that names any of them wins outright, so a shared
 * link always opens as sent.
 *
 * Only plain strings are kept. A custom time range is never kept (it is a
 * moment, not a preference), so a remembered range is always a preset.
 * Storage can be missing or full (private mode); every access is guarded and
 * the page works without it.
 */
import { redirect } from '@tanstack/react-router'
import { useEffect, useRef } from 'react'

const PREFIX = 'everstack.page-memory.'

export type PageMemory = Record<string, string>

export function readPageMemory(page: string): PageMemory {
  if (typeof window === 'undefined') return {}
  try {
    const raw = window.localStorage.getItem(PREFIX + page)
    const parsed: unknown = raw ? JSON.parse(raw) : null
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {}
    const out: PageMemory = {}
    for (const [k, v] of Object.entries(parsed)) if (typeof v === 'string' && v !== '') out[k] = v
    return out
  } catch {
    return {}
  }
}

/** What to keep of a page's search: the named keys, minus a custom range. */
export function pageMemoryOf(search: Record<string, unknown>, keys: readonly string[]): PageMemory {
  const out: PageMemory = {}
  for (const k of keys) {
    const v = search[k]
    if (typeof v === 'string' && v !== '') out[k] = v
  }
  if (out.range === 'custom') {
    delete out.range
    delete out.from
    delete out.to
  }
  delete out.from
  delete out.to
  return out
}

export function writePageMemory(page: string, memory: PageMemory) {
  if (typeof window === 'undefined') return
  try {
    window.localStorage.setItem(PREFIX + page, JSON.stringify(memory))
  } catch {
    // Storage unavailable: the page still works, it just will not remember.
  }
}

/** Whether a raw search string ("?tab=x&range=1h") names any of `keys`. */
export function searchNamesAny(searchStr: string, keys: readonly string[]): boolean {
  const params = new URLSearchParams(searchStr.startsWith('?') ? searchStr.slice(1) : searchStr)
  return keys.some((k) => params.has(k))
}

/**
 * The search to open the page with: the remembered values over the URL's,
 * or null when the URL names any remembered key or nothing is remembered.
 * `valid` checks the merged search against the route's schema, so a value
 * a later release no longer accepts is dropped rather than breaking the page.
 */
export function restoredSearch(
  page: string,
  keys: readonly string[],
  location: { searchStr: string; search: unknown },
  valid: (search: Record<string, unknown>) => boolean = () => true,
): Record<string, unknown> | null {
  if (searchNamesAny(location.searchStr, keys)) return null
  const memory = readPageMemory(page)
  const kept = Object.fromEntries(Object.entries(memory).filter(([k]) => keys.includes(k)))
  if (Object.keys(kept).length === 0) return null
  const merged = { ...((location.search as Record<string, unknown>) ?? {}), ...kept }
  return valid(merged) ? merged : null
}

/**
 * A route's beforeLoad that reopens the page as it was last left. Use with
 * the route's own schema: `beforeLoad: restorePageMemory('metrics', KEYS,
 * (s) => schema.safeParse(s).success)`.
 */
export function restorePageMemory(
  page: string,
  keys: readonly string[],
  valid?: (search: Record<string, unknown>) => boolean,
) {
  return ({ location }: { location: { pathname: string; searchStr: string; search: unknown } }) => {
    const search = restoredSearch(page, keys, location, valid)
    if (search) throw redirect({ to: location.pathname as never, search: search as never, replace: true })
  }
}

/** Keeps the page's current view, range and filters for its next visit. */
export function useRememberPage(page: string, search: Record<string, unknown>, keys: readonly string[]) {
  const memory = pageMemoryOf(search, keys)
  const sig = JSON.stringify(memory)
  const opened = useRef<string | null>(null)
  useEffect(() => {
    // A page that opens on its defaults keeps what is stored. Going back to
    // the defaults after choosing something else is a choice too, so it is
    // written (otherwise the old view would come back on the next visit).
    if (opened.current !== page) {
      opened.current = page
      if (sig === '{}') return
    }
    writePageMemory(page, JSON.parse(sig) as PageMemory)
  }, [page, sig])
}
