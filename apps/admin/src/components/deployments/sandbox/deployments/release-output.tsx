/**
 * What a deployment's checkout, build and start printed, drawn the way the
 * sandbox's Logs tab draws history: a dark pane of monospace rows, a clock
 * on the left, and a sticky heading where one step's output ends and the
 * next begins. It follows the end while the deployment runs.
 */
import { useEffect, useMemo, useRef, useState } from 'react'
import { Button } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { SkelLine } from '@everstack/ui/rows'
import { replayBlock, replayMask } from '@/lib/replay-privacy'
import type { ReleaseLogLine } from '@/server/sandbox-app'
import { formatClock } from '../log-rows'
import { useReleaseLogs } from './use-deployments'

const PHASE_LABEL: Record<string, string> = { checkout: 'Checkout', build: 'Build', start: 'Start' }
const phaseLabel = (phase: string) => PHASE_LABEL[phase] ?? (phase ? phase.slice(0, 1).toUpperCase() + phase.slice(1) : 'Output')

const ROW = 'grid grid-cols-[92px_minmax(0,1fr)] items-baseline gap-x-2.5 px-3 py-0.5'
const SKELETON_WIDTHS = ['w-1/3', 'w-2/3', 'w-1/2', 'w-3/5', 'w-2/5', 'w-3/4']

/** Consecutive lines of one step, under one heading. */
function groupByPhase(lines: readonly ReleaseLogLine[]) {
  const groups: { phase: string; at: number; lines: ReleaseLogLine[] }[] = []
  lines.forEach((line, index) => {
    const last = groups[groups.length - 1]
    if (last && last.phase === line.phase) last.lines.push(line)
    else groups.push({ phase: line.phase, at: index, lines: [line] })
  })
  return groups
}

function Message({ title, children, action }: { title: string; children: string; action?: { label: string; onClick: () => void } }) {
  return (
    <div className="px-4 py-8 text-center">
      <p className="text-[13px] font-medium text-brand-main-50">{title}</p>
      <p className="mx-auto mt-1 max-w-[26rem] text-xs text-brand-main-400">{children}</p>
      {action && (
        <Button variant="outline" size="xs" className="mt-3" onClick={action.onClick}>
          {action.label}
        </Button>
      )}
    </div>
  )
}

export function ReleaseOutput({ sandboxId, releaseId, live }: { sandboxId: string; releaseId: string; live: boolean }) {
  const { status, lines, error, retry } = useReleaseLogs(sandboxId, releaseId, { enabled: true, live })
  const groups = useMemo(() => groupByPhase(lines), [lines])
  const pane = useRef<HTMLDivElement>(null)
  const [following, setFollowing] = useState(true)
  const [copied, setCopied] = useState(false)

  // Keep the end in view while new lines arrive, unless the reader scrolled up.
  useEffect(() => {
    const el = pane.current
    if (el && following) el.scrollTop = el.scrollHeight
  }, [lines.length, following])

  const count = lines.length
  return (
    <div className="border-t border-[var(--es-edge)] py-3">
      <div className="mb-2 flex min-h-6 flex-wrap items-center gap-x-3 gap-y-1">
        <h3 className="text-[13px] text-brand-main-100">Build output</h3>
        {live && (
          <span className="inline-flex items-center gap-1.5 text-xs text-brand-main-400">
            <span aria-hidden className="relative flex size-1.5 shrink-0">
              <span className="absolute inline-flex size-full animate-ping rounded-full bg-success-solid opacity-60 motion-reduce:hidden" />
              <span className="relative inline-flex size-1.5 rounded-full bg-success-solid" />
            </span>
            Following
          </span>
        )}
        {count > 0 && (
          <span className="ml-auto flex items-center gap-3 text-xs text-brand-main-400">
            <span className="tabular-nums">
              {count.toLocaleString()} {count === 1 ? 'line' : 'lines'}
            </span>
            <button
              type="button"
              aria-label="Copy build output"
              className="text-brand-main-100 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
              onClick={() => {
                void navigator.clipboard?.writeText(lines.map((line) => line.text).join('\n'))
                setCopied(true)
                window.setTimeout(() => setCopied(false), 1500)
              }}
            >
              {copied ? 'Copied' : 'Copy'}
            </button>
          </span>
        )}
      </div>
      <div
        ref={pane}
        role="log"
        aria-label="Build output"
        aria-busy={status === 'loading' || undefined}
        tabIndex={0}
        onScroll={(event) => {
          const el = event.currentTarget
          setFollowing(el.scrollHeight - el.scrollTop - el.clientHeight < 40)
        }}
        className="max-h-[28rem] overflow-y-auto rounded-md bg-brand-main-900 shadow-[inset_0_0_0_0.5px_var(--es-edge)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
      >
        {status === 'loading' ? (
          <ul aria-label="Loading build output" className="py-2">
            {SKELETON_WIDTHS.map((width) => (
              <li key={width} aria-hidden className={`${ROW} py-1.5`}>
                <SkelLine className="w-[78px]" />
                <SkelLine className={width} />
              </li>
            ))}
          </ul>
        ) : status === 'error' && count === 0 ? (
          <Message title="Could not load the build output" action={{ label: 'Try again', onClick: retry }}>
            {error?.message ?? 'The gateway did not answer.'}
          </Message>
        ) : count === 0 ? (
          live ? (
            <Message title="Waiting for output">Lines appear here as the checkout, build and start commands print them.</Message>
          ) : (
            <Message title="No build output">
              Nothing the checkout, build or start printed was kept for this deployment. An instance set to keep no customer content keeps none.
            </Message>
          )
        ) : (
          <>
            {groups.map((group) => (
              <section key={group.at} {...replayBlock} aria-label={phaseLabel(group.phase)}>
                <h4 className="sticky top-0 z-[1] border-b border-[var(--es-edge)] bg-brand-main-900 px-3 py-1 text-[11px] font-medium text-brand-main-400">
                  {phaseLabel(group.phase)}
                </h4>
                <ol className="py-1">
                  {group.lines.map((line, index) => (
                    <li key={line.cursor ?? `${group.at}-${index}`} className={ROW}>
                      <span className="font-mono text-[11px] tabular-nums text-brand-main-400" {...replayBlock} title={line.timestamp}>
                        {formatClock(line.timestamp ? new Date(line.timestamp) : null)}
                      </span>
                      <span className="min-w-0 whitespace-pre-wrap break-words font-mono text-xs text-brand-main-50" {...replayMask}>
                        {line.text || ' '}
                      </span>
                    </li>
                  ))}
                </ol>
              </section>
            ))}
            {status === 'error' && (
              <p role="alert" className="flex items-center justify-center gap-2 border-t border-[var(--es-edge)] px-3 py-2 text-xs text-brand-main-400">
                Could not read the newest output.
                <Button variant="transparent" size="xs" className="h-6 px-2 text-brand-main-200" onClick={retry}>
                  Retry
                </Button>
              </p>
            )}
          </>
        )}
      </div>
      {!following && count > 0 && (
        <button
          type="button"
          className="mt-2 inline-flex items-center gap-1.5 text-xs text-brand-main-200 underline decoration-dashed decoration-[var(--es-edge-strong)] underline-offset-4 outline-none hover:text-brand-main-50 focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]"
          onClick={() => {
            setFollowing(true)
            if (pane.current) pane.current.scrollTop = pane.current.scrollHeight
          }}
        >
          <Iconify.Icon aria-hidden icon="heroicons:arrow-down" className="size-3" />
          Jump to latest
        </button>
      )}
    </div>
  )
}
