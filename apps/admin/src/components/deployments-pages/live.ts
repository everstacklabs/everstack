import { useEffect, useRef, useState } from 'react'
import { NewerGatewayError, ScopeNotFoundError, ScopeReadError, scopeLogStream, type ScopeEcho } from '@/server/hosting-scopes'
import { rawLine, type Followed } from './lines'

/**
 * Why no new lines arrive. `reconnecting` clears by itself; the rest stop
 * Live. `busy`: too many streams are open. `off`: this caller or gateway
 * cannot follow. `rejected`: the gateway does not take this request.
 * `large`: the scope is more than one stream carries.
 */
export type LiveProblem = 'reconnecting' | 'busy' | 'off' | 'rejected' | 'large'

const KEEP = 1_000
const FIRST_WAIT = 1_000
const LONGEST_WAIT = 30_000
const BUSY_WAIT = 15_000
const BUSY_TRIES = 2
/** A stream that stayed open this long was a good one: waits start over. */
const LASTED = 30_000
/** A new stream repeats this much from before it opened. */
const REPLAY = 30_000
/** History asked for this recently still meets what a new stream repeats. */
const RECENT = 20_000

type State = Followed & { id: string; problem?: LiveProblem }

/**
 * New lines at a scope, newest first, while `on`. History is read beside
 * the stream, not from it: the gateway repeats the last moments before a
 * stream opens, so the two overlap and lines are joined by id.
 *
 * Lines belong to the stream that brought them. Where the right to read may
 * have moved (the gateway says so, or nobody was looking: a machine can go
 * private without a word to a closed stream) they go at once and history is
 * read again. After a plain break they stay only until history, or the next
 * stream, answers anew. A new person, organization, scope or filter is a new
 * `id`: none of its lines carry over.
 */
export function useLiveLines(scope: ScopeEcho | undefined, { on, id, search, errorsOnly, resync, onRunning }: {
  /** 0 is off; each new number is a new try. */
  on: number
  /** Who, which scope and which filter: lines of one never show under another. */
  id: string
  search: string
  errorsOnly: boolean
  /** Reads history again. `anew`: a read already on its way is too old. */
  resync: (anew: boolean) => void
  /** Whether a stream is open or will be tried again: then it, not a poll, has history read. */
  onRunning: (running: boolean) => void
}): Followed & { problem?: LiveProblem } {
  const [state, setState] = useState<State>({ id, lines: [] })
  const target = useRef(scope)
  useEffect(() => { target.current = scope })
  const active = scope ? on : 0
  useEffect(() => {
    const echo = target.current
    if (!active || !echo) return
    let open: AbortController | undefined
    let timer: ReturnType<typeof setTimeout> | undefined
    let wait = FIRST_WAIT
    let over = false
    let refusals = 0
    let asked = 0
    // History is behind: a stream has run since it was last asked for.
    let due = true

    const history = () => {
      resync(asked > 0)
      asked = Date.now()
      due = false
    }
    /** Lets go of every line, and of history read before now. */
    const forget = () => {
      setState((now) => ({ id, lines: [], from: Date.now(), problem: now.id === id ? now.problem : undefined }))
      due = true
    }
    const say = (problem: LiveProblem) => setState((now) => (now.id === id ? { ...now, problem } : { id, lines: [], problem }))
    const finish = (problem: LiveProblem) => {
      over = true
      onRunning(false)
      say(problem)
    }
    const again = (least = 0) => {
      say('reconnecting')
      timer = setTimeout(follow, Math.max(wait, least))
      wait = Math.min(wait * 2, LONGEST_WAIT)
    }
    const follow = async () => {
      const mine = new AbortController()
      open = mine
      let opened = 0
      if (due || Date.now() - asked > RECENT) history()
      /** The stream is closed: how long it was open decides how soon the next may be. */
      const closed = () => {
        if (!opened) return
        const ended = Date.now()
        if (ended - opened >= LASTED) {
          wait = FIRST_WAIT
          refusals = 0
        }
        setState((now) => (now.id === id ? { ...now, open: false, ended } : now))
      }
      try {
        const end = await scopeLogStream(mine.signal, echo, { search: search || undefined, errors_only: errorsOnly || undefined }, (batch) => {
          if (mine.signal.aborted) return
          const at = Date.now()
          const first = !opened
          if (first) opened = at
          due = true
          const fresh = batch.map(rawLine).reverse()
          setState((now) => {
            const held = !first && now.id === id ? now : undefined
            if (held && !fresh.length) return held
            const lines = [...fresh, ...(held?.lines ?? [])]
            // After `forget`, only history read since then counts.
            const from = held ? held.from : Math.max(at - REPLAY, now.id === id ? now.from ?? 0 : 0)
            return { id, open: true, lines: lines.slice(0, KEEP), from, dropped: lines.length > KEEP ? at : held?.dropped }
          })
        })
        if (mine.signal.aborted) return
        closed()
        if (end === 'access_lost' || end === 'scope_changed') {
          forget()
          history()
          if (end === 'access_lost') return finish('off')
        }
        again()
      } catch (error) {
        if (mine.signal.aborted) return
        closed()
        const status = error instanceof ScopeReadError ? error.status : undefined
        const refused = error instanceof ScopeNotFoundError || error instanceof NewerGatewayError || status === 403
        if (refused || status === 409) {
          forget()
          history()
          return refused ? finish('off') : again()
        }
        if (status === 400) return finish('rejected')
        if (status === 422) return finish('large')
        if (error instanceof ScopeReadError && error.code === 'too_many_streams') {
          if (++refusals > BUSY_TRIES) return finish('busy')
          // Another tab may close: ask again when the gateway says to.
          say('busy')
          timer = setTimeout(follow, error.retryAfter ?? BUSY_WAIT)
          return
        }
        again(status === 429 ? (error as ScopeReadError).retryAfter : 0)
      }
    }
    const pause = () => {
      clearTimeout(timer)
      open?.abort()
    }
    const onVisibility = () => {
      pause()
      forget()
      if (document.hidden) return
      if (over) history()
      else void follow()
    }
    setState({ id, lines: [] })
    onRunning(true)
    if (!document.hidden) void follow()
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      document.removeEventListener('visibilitychange', onVisibility)
      pause()
      onRunning(false)
    }
  }, [active, id, search, errorsOnly, resync, onRunning])
  return active > 0 && state.id === id ? state : NONE
}

const NONE: Followed = { lines: [] }
