// Decides which milestones are lit on screen, and plays the moment for each
// new one exactly once. The server says what is done; this hook only holds a
// milestone back for the second or two its moment takes to play.
import { useCallback, useLayoutEffect, useMemo, useRef, useState, type RefObject } from 'react'
import { flushSync } from 'react-dom'
import {
  AGENT_CONNECTED,
  agentClientLabel,
  allLit,
  clockLabel,
  suggestTrack,
  trackComplete,
  type MapProgress,
  type TrackId,
} from '@/lib/onboarding-map/progress'
import { planMoments, readPlayed, writePlayed } from '@/lib/onboarding-map/played'
import type { MomentContext, MomentEngine } from './moments'

const NOTHING: ReadonlySet<string> = new Set()

export interface MomentEnv {
  provider: number
  agentsLocked: boolean
  locked: ReadonlySet<TrackId>
}

export interface MomentsHandle {
  // Lit on screen: done on the server, and its moment (if any) has landed.
  lit: ReadonlySet<string>
  // Done on the server, moment still playing.
  pending: ReadonlySet<string>
  // The first read has been applied, so `lit` can be trusted.
  ready: boolean
}

export function useMoments({
  progress,
  loaded,
  tenantId,
  engineRef,
  envRef,
  notify,
}: {
  progress: MapProgress
  loaded: boolean
  tenantId: string
  // The engine the shell built on its own elements, when it is mounted.
  engineRef: RefObject<MomentEngine | null>
  envRef: RefObject<MomentEnv>
  // A line for the map's toast.
  notify: (text: string) => void
}): MomentsHandle {
  const [pending, setPending] = useState<ReadonlySet<string>>(NOTHING)
  const [ready, setReady] = useState(false)
  const queue = useRef<Promise<void>>(Promise.resolve())
  const pendingRef = useRef<ReadonlySet<string>>(NOTHING)
  const progressRef = useRef(progress)
  progressRef.current = progress

  const update = useCallback((next: ReadonlySet<string>, sync = false) => {
    pendingRef.current = next
    if (sync) flushSync(() => setPending(next))
    else setPending(next)
  }, [])

  const litNow = () => {
    const out = new Set(progressRef.current.done)
    for (const id of pendingRef.current) out.delete(id)
    return out
  }

  const run = useCallback(
    async (id: string) => {
      const engine = engineRef.current
      const before = litNow()
      const env = envRef.current
      const ctx: MomentContext = {
        has: (x) => before.has(x),
        provider: env.provider,
        agentsLocked: env.agentsLocked,
      }
      let settled = false
      const settle = () => {
        if (settled) return
        settled = true
        const next = new Set(pendingRef.current)
        next.delete(id)
        // Synchronous, so the moment's last beats play on the new state.
        update(next, true)
      }
      try {
        if (engine) await engine.play(id, ctx, settle)
      } catch {
        // A moment is decoration. The state still lands.
      } finally {
        settle()
      }

      const p = progressRef.current
      const lit = litNow()
      if (id === AGENT_CONNECTED) {
        notify(`${agentClientLabel(p.agentClient)} connected to your gateway`)
        return
      }
      const track = p.tracks.find((t) => t.steps.includes(id))
      if (!track || !trackComplete(track, lit)) return
      await engineRef.current?.burst(`hot-${track.id}`)
      if (allLit(p, lit)) {
        notify('Your stack is live')
        void engineRef.current?.burst('n-gw')
        return
      }
      const at = clockLabel(p, lit, id)
      const next = suggestTrack(p, lit, envRef.current.locked)
      const nextName = p.tracks.find((t) => t.id === next)?.name
      notify(`${track.name} done${at ? ` at ${at}` : ''}${nextName ? `. Next: ${nextName}` : ''}`)
    },
    // The refs are stable; `update` and `notify` are too.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [update, notify],
  )

  // Before paint, so a milestone that is about to play is never drawn lit
  // for a frame first.
  useLayoutEffect(() => {
    if (!loaded || !tenantId) return
    const played = readPlayed(tenantId)
    const plan = planMoments(progress, played)
    // Save even an empty first read. Otherwise the first completed step
    // still looks like a first visit and its moment is silently skipped.
    if (played === null || plan.play.length > 0 || plan.silent.length > 0) {
      writePlayed(tenantId, plan.played)
    }
    if (plan.play.length > 0) {
      update(new Set([...pendingRef.current, ...plan.play]))
      for (const id of plan.play) {
        queue.current = queue.current.then(() => run(id))
      }
    }
    setReady(true)
  }, [progress, loaded, tenantId, run, update])

  const lit = useMemo(() => {
    if (!ready) return NOTHING
    if (pending.size === 0) return progress.done
    const out = new Set(progress.done)
    for (const id of pending) out.delete(id)
    return out
  }, [ready, pending, progress.done])

  return { lit, pending, ready }
}
