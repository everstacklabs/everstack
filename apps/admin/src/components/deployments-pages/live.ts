import { useEffect, useRef, useState } from 'react'
import { NewerGatewayError, ScopeNotFoundError, ScopeReadError, scopeLogStream, type ScopeEcho } from '@/server/hosting-scopes'
import { rawLine, type RawLine } from './lines'

/** `busy`: too many streams are open. `off`: this caller or gateway cannot follow. */
export type LiveProblem = 'busy' | 'off'

const KEEP = 1_000
const FIRST_WAIT = 1_000
const LONGEST_WAIT = 30_000
const BUSY_WAIT = 15_000
const BUSY_TRIES = 2

/**
 * New lines at a scope, newest first, while `on`. History is read beside
 * the stream, not from it: the gateway replays the last moments before a
 * stream opens, so the two overlap and lines are joined by id. A hidden tab
 * holds no stream; it resumes, or reads history again, when shown. A new
 * person, organization, scope or filter is a new `id`: its stream closes and
 * none of its lines carry over.
 */
export function useLiveLines(scope: ScopeEcho | undefined, { on, id, search, errorsOnly, resync, onFollowing }: {
  /** 0 is off; each new number is a new try. */
  on: number
  /** Who, which scope and which filter: lines of one never show under another. */
  id: string
  search: string
  errorsOnly: boolean
  /** Reads history again after lines may have been missed. */
  resync: () => void
  onFollowing: (following: boolean) => void
}): { lines: RawLine[]; problem?: LiveProblem } {
  const [state, setState] = useState<{ id: string; lines: RawLine[]; problem?: LiveProblem }>({ id, lines: [] })
  const target = useRef(scope)
  useEffect(() => { target.current = scope })
  const active = scope ? on : 0
  useEffect(() => {
    const echo = target.current
    if (!active || !echo) return
    let open: AbortController | undefined
    let timer: ReturnType<typeof setTimeout> | undefined
    let resume: string | undefined
    let wait = FIRST_WAIT
    let over = false
    let refusals = 0

    const again = () => {
      onFollowing(false)
      timer = setTimeout(follow, wait)
      wait = Math.min(wait * 2, LONGEST_WAIT)
    }
    const say = (problem: LiveProblem) => {
      onFollowing(false)
      setState((now) => ({ id, lines: now.id === id ? now.lines : [], problem }))
    }
    const finish = (problem: LiveProblem) => {
      over = true
      say(problem)
    }
    const follow = async () => {
      const mine = new AbortController()
      open = mine
      if (!resume) resync()
      try {
        const end = await scopeLogStream(mine.signal, echo, { search: search || undefined, errors_only: errorsOnly || undefined, resume }, (batch, next) => {
          if (mine.signal.aborted) return
          resume = next
          wait = FIRST_WAIT
          refusals = 0
          onFollowing(true)
          const fresh = batch.map(rawLine).reverse()
          setState((now) => (!fresh.length && now.id === id && !now.problem ? now : { id, lines: [...fresh, ...(now.id === id ? now.lines : [])].slice(0, KEEP) }))
        })
        if (mine.signal.aborted) return
        if (end === 'access_lost') {
          // What was followed may no longer be read: drop it and ask again.
          setState({ id, lines: [] })
          resync()
          return finish('off')
        }
        if (end === 'gap' || end === 'scope_changed') resume = undefined
        again()
      } catch (error) {
        if (mine.signal.aborted) return
        if (error instanceof ScopeReadError && error.status === 429) {
          if (++refusals > BUSY_TRIES) return finish('busy')
          // Another tab may close: ask again when the gateway says to.
          say('busy')
          timer = setTimeout(follow, error.retryAfter ?? BUSY_WAIT)
          return
        }
        if (error instanceof ScopeNotFoundError || error instanceof NewerGatewayError || (error instanceof ScopeReadError && error.status === 403)) return finish('off')
        resume = undefined
        again()
      }
    }
    const pause = () => {
      clearTimeout(timer)
      open?.abort()
      onFollowing(false)
    }
    const onVisibility = () => {
      if (over) return
      pause()
      if (!document.hidden) void follow()
    }
    setState({ id, lines: [] })
    if (!document.hidden) void follow()
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      document.removeEventListener('visibilitychange', onVisibility)
      pause()
    }
  }, [active, id, search, errorsOnly, resync, onFollowing])
  const mine = active > 0 && state.id === id
  return { lines: mine ? state.lines : [], problem: mine ? state.problem : undefined }
}
