import { useEffect, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link, useRouterState } from '@tanstack/react-router'
import { ArrowUpRight, ChevronDown, ChevronUp, CircleCheck, CircleDashed, CircleX, LoaderCircle } from 'lucide-react'
import { durationWords, releaseSteps } from '@/components/deployments/sandbox/deployments/release-model'
import { useReleaseLogs } from '@/components/deployments/sandbox/deployments/use-deployments'
import { useHostingInfo, useHostingKey } from '@/components/layout/shell/hosting-scope'
import { publicAddress } from '@/lib/hosting-address'
import { replayBlock } from '@/lib/replay-privacy'
import type { Environment } from '@/server/hosting-projects'
import { sandboxRelease } from '@/server/sandbox-app'
import { releaseNumber } from './app-detail'
import { excerpt, releaseSource } from './release-summary'

// One log dock follows the latest observed candidate. A still-live previous
// release must never turn the candidate's banner green.
export function useProjectBuild(environment: Environment) {
  const key = useHostingKey()
  const hint = useRouterState({ select: ({ location }) => location.state.hostingBuild })
  const submitted = hint && hint.scope === JSON.stringify(key) && hint.project === environment.project.id ? hint : undefined
  const [seen, setObserved] = useState<{ machine: string; id: string; submitted?: string }>()
  const observed = seen?.submitted === submitted?.id ? seen ?? submitted : submitted
  const components = environment.components.filter((item) => item.placement === 'placed' && item.sandbox_id && item.app)
  const pending = (submitted && components.find((item) => item.sandbox_id === submitted.machine &&
    item.app?.pending_release === submitted.id)) ?? components.find((item) => item.app?.pending_release)
  const machine = pending?.sandbox_id
  const release = pending?.app?.pending_release
  useEffect(() => {
    if (machine && release) setObserved({ machine, id: release, submitted: submitted?.id })
  }, [machine, release, submitted?.id])
  const previous = observed && components.find((item) => item.sandbox_id === observed.machine &&
    (item.app?.serving_release === observed.id || item.app?.last_failure === observed.id))
  const failed = components.find((item) => item.app?.last_failure && !item.app.serving_release)
  const target = pending ?? previous ?? failed
  const sandboxId = target?.sandbox_id
  const id = release ?? (previous ? observed?.id : failed?.app?.last_failure)
  const live = !!id && target?.app?.serving_release === id && target.app.healthy === true
  const state = pending ? 'building' : live ? 'live' : target?.app?.last_failure === id ? 'failed' : undefined
  const query = useQuery({
    queryKey: ['hosting-build', ...key, sandboxId, id, state],
    enabled: !!sandboxId && !!id && !!state,
    retry: false,
    gcTime: 0,
    refetchInterval: pending ? 2500 : false,
    queryFn: async ({ signal }) => {
      if (!sandboxId || !id) return null
      const row = await sandboxRelease(sandboxId, id, signal)
      if (!row || row.id !== id) return null
      return {
        steps: releaseSteps(row, { active_release: live ? id : undefined }).filter((step) => step.applies),
        source: releaseSource(row),
        detail: excerpt(row.detail), duration: durationWords(row.duration_ms),
      }
    },
  })
  if (!state || !target || !id || !sandboxId) return
  const steps = query.data?.steps ?? []
  const current = steps.findIndex((step) => ['in_progress', 'queued', 'failed'].includes(step.status))
  return {
    state, id, sandboxId, name: target.name, steps, current, detail: query.data?.detail, duration: query.data?.duration,
    source: query.data?.source, address: publicAddress(target.app?.url), serving: !!target.app?.serving_release,
  }
}

export type Build = NonNullable<ReturnType<typeof useProjectBuild>>

export function BuildPreview({ build }: { build: Build }) {
  const { current, steps, state } = build
  return (
    <div className="stack-progress">
      {!steps.length && <span>{state === 'failed' ? 'Build failed' : 'Building release'}</span>}
      {steps.map((step, index) => {
        const done = step.status === 'succeeded'
        const active = current === index
        const bad = step.status === 'failed'
        const Icon = done ? CircleCheck : bad ? CircleX : active ? LoaderCircle : CircleDashed
        return (
          <span key={step.name} className={'flex items-center gap-2 ' + (bad ? 'text-danger' : active ? 'text-brand-main-50' : '')}>
            <Icon aria-hidden size={14} className={done ? 'text-[var(--hosting-live)]' : active && !bad ? 'motion-safe:animate-spin' : ''} />
            <span className="flex-1">{step.label}{bad && ' failed'}</span>
            <span>{durationWords(step.ms)}</span>
          </span>
        )
      })}
      {state === 'building' && current >= 0 && <progress aria-label="Build progress" value={current} max={steps.length} />}
    </div>
  )
}

export function BuildBanner({ build }: { build: Build }) {
  const project = useHostingInfo()?.project
  const { name, state, current, steps, address, detail, serving } = build
  const Icon = state === 'live' ? CircleCheck : state === 'failed' ? CircleX : LoaderCircle
  const heading = state === 'live' ? name + ' is live' + (address ? ' at ' + address.host : '')
    : state === 'failed' ? 'Build failed for ' + name
      : 'Building ' + name + (current >= 0 ? ', step ' + (current + 1) + ' of ' + steps.length : '')
  return (
    <div role="status" className="stack-banner" data-state={state} {...replayBlock}>
      <span><Icon size={17} aria-hidden className={state === 'building' ? 'motion-safe:animate-spin' : ''} /></span>
      <div className="grid min-w-0 flex-1">
        <strong className="truncate font-medium text-brand-main-50">{heading}</strong>
        <span className="start-meta truncate">{state === 'live' ? (build.duration && 'Deployed in ' + build.duration)
          : state === 'failed' ? detail || 'Review the release output before trying again.'
            : serving ? 'The previous release is still serving.' : 'Follow the build output below.'}</span>
      </div>
      {state === 'live' && address && <a {...replayBlock} href={address.href} target="_blank" rel="noreferrer" className="hosting-control">
        Open <ArrowUpRight size={14} aria-hidden />
      </a>}
      <Link to="/hosting/apps/$sandboxId/releases/$releaseId" state={{ hostingProject: project }}
        params={{ sandboxId: build.sandboxId, releaseId: build.id }} className="hosting-control">
        {state === 'failed' ? 'Show the error' : 'View release'}
      </Link>
      {state === 'failed' && <Link to="/hosting/apps/$sandboxId" state={{ hostingProject: project }}
        params={{ sandboxId: build.sandboxId }} search={{ tab: 'settings' }} className="start-quiet">
        Build settings
      </Link>}
    </div>
  )
}

export function BuildDock({ build }: { build: Build }) {
  const [open, setOpen] = useState(true)
  const [deploy, setDeploy] = useState(false)
  const output = useRef<HTMLDivElement>(null)
  const following = useRef(true)
  const busy = build.state === 'building'
  const logs = useReleaseLogs(build.sandboxId, build.id, { enabled: open, live: busy })
  const visible = logs.lines.filter((line) => (line.phase === 'start') === deploy)
  const first = Date.parse(logs.lines[0]?.timestamp ?? '')
  const elapsed = (timestamp: string) => {
    const seconds = Math.floor((Date.parse(timestamp) - first) / 1000)
    if (!Number.isFinite(seconds) || seconds < 0) return ''
    return String(Math.floor(seconds / 60)).padStart(2, '0') + ':' + String(seconds % 60).padStart(2, '0')
  }
  useEffect(() => { if (build.state === 'live') setOpen(false) }, [build.state])
  useEffect(() => {
    if (output.current && following.current) output.current.scrollTop = output.current.scrollHeight
  }, [visible.length, deploy])
  const Icon = open ? ChevronDown : ChevronUp
  return (
    <section aria-label="Logs" className="stack-logs" {...replayBlock}>
      <header>
        {['Build logs', 'Deploy logs'].map((name, index) => (
          <button type="button" key={name} aria-pressed={deploy === !!index}
            onClick={() => { setDeploy(!!index); setOpen(true); following.current = true }}>{name}</button>
        ))}
        <span className="start-meta ml-auto max-[860px]:hidden">Release {releaseNumber(build.id)} · {busy ? 'Following' : build.state}
          {!busy && build.duration && ' after ' + build.duration}</span>
        <button type="button" className="start-quiet max-[860px]:ml-auto" aria-label="Toggle logs" aria-expanded={open}
          onClick={() => setOpen(!open)}><Icon size={14} aria-hidden /></button>
      </header>
      {open && <div ref={output} className="stack-log-lines" onScroll={(event) => {
        const node = event.currentTarget
        following.current = node.scrollHeight - node.clientHeight - node.scrollTop < 20
      }}>
        {logs.error ? <button type="button" className="underline" onClick={logs.retry}>Couldn’t read logs. Try again</button>
          : !visible.length && <span>{busy ? 'Waiting for output…' : 'No output recorded.'}</span>}
        {visible.map((line, index) => (
          <div key={line.cursor || index} className={/\b(error|failed)\b/i.test(line.text) ? 'text-danger' : ''}>
            <span>{elapsed(line.timestamp)}</span><span>{excerpt(line.text, 1000) ?? ''}</span>
          </div>
        ))}
      </div>}
    </section>
  )
}
