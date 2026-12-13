import { useEffect, useMemo, useState } from 'react'
import { calculateTimeRange } from '@/lib/time-ranges'
import type { TimeRangePreset } from '@/stores/logs-store'

export function timestampMs(timestamp?: { seconds: bigint; nanos: number }) {
  return timestamp
    ? Number(timestamp.seconds) * 1000 + timestamp.nanos / 1e6
    : 0
}

// Keep the RPC bounds fixed while following a live stream. Pause and refresh
// take a new snapshot at the instant of the action, including the current minute.
export function useObservabilityRange(
  preset: TimeRangePreset,
  live: boolean,
  from?: string,
  to?: string,
) {
  const [revision, setRevision] = useState(0)
  const [now, setNow] = useState(Date.now)
  const custom = Boolean(from && to)
  const snapshot = useMemo(() => {
    if (from && to) {
      return {
        from: new Date(from).toISOString(),
        to: new Date(to).toISOString(),
      }
    }
    return calculateTimeRange(preset)
  }, [preset, from, to, live, revision])

  useEffect(() => {
    if (!live) return
    const timer = setInterval(() => setNow(Date.now()), 10_000)
    return () => clearInterval(timer)
  }, [live])

  const shift = live && !custom ? Math.max(0, now - Date.parse(snapshot.to)) : 0
  return {
    stableFrom: snapshot.from,
    stableTo: snapshot.to,
    from: shift
      ? new Date(Date.parse(snapshot.from) + shift).toISOString()
      : snapshot.from,
    to: live
      ? new Date(Math.max(now, Date.parse(snapshot.from))).toISOString()
      : snapshot.to,
    refresh: (refetch: () => void) => {
      if (custom) refetch()
      else setRevision((value) => value + 1)
    },
  }
}
