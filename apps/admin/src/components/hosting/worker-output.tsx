import { useEffect, useRef, useState } from 'react'
import { fetchSandboxLogHistory } from '@/hooks/deployments/use-sandbox-log-history'
import { getApiBaseUrl } from '@/lib/api-url'
import { replayBlock } from '@/lib/replay-privacy'
import type { SandboxLogFilter } from '@/utils/esql/sandbox-logs'
import { excerpt } from './release-summary'

const output: SandboxLogFilter = ['stdout', 'stderr'].map((value) => [{ field: 'stream', op: '=', value }])

// The gateway limits concurrent history scans. Queue work, never its
// results. A worker that scrolls away before its turn can rejoin later.
let tail = Promise.resolve()

export function WorkerOutput({ id }: { id: string }) {
  const root = useRef<HTMLDivElement>(null)
  const [lines, setLines] = useState<string[]>()
  const instance = getApiBaseUrl()
  useEffect(() => {
    if (!root.current || typeof IntersectionObserver === 'undefined') return
    const controller = new AbortController()
    let visible = false
    let queued = false
    const observer = new IntersectionObserver(([entry]) => {
      visible = entry.isIntersecting
      if (!visible || queued) return
      queued = true
      tail = tail.then(async () => {
        if (controller.signal.aborted || instance !== getApiBaseUrl()) return
        if (!visible) {
          queued = false
          return
        }
        observer.disconnect()
        const signal = AbortSignal.any([controller.signal, AbortSignal.timeout(6000)])
        try {
          const page = await fetchSandboxLogHistory(id, { limit: 5, filter: output, retryBusy: false }, signal)
          if (signal.aborted || !page.enabled) return
          const rows = (page.rows ?? []).filter((row) => row.sandbox_id === id &&
            (row.stream === 'stdout' || row.stream === 'stderr'))
          setLines(rows.slice(0, 5).reverse().map((row) => excerpt(row.line) ?? '[redacted]'))
        } catch {
          // History can be disabled or busy. Leave the worker usable.
        }
      })
    })
    observer.observe(root.current)
    return () => {
      observer.disconnect()
      controller.abort()
    }
  }, [id, instance])

  return (
    <div ref={root} {...replayBlock} className="hosting-output">
      {lines?.length ? lines.map((line, index) => <span key={index}>{line}</span>) : <span>Background worker</span>}
    </div>
  )
}
