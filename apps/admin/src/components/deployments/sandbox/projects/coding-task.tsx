import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Download, FileDiff, History, Play, RefreshCw, Square } from 'lucide-react'
import { ui } from '@everstack/ui'
import { SkelRows, SlidingTabsList, SlidingTabsTrigger } from '@everstack/ui/rows'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { ModelPicker } from '@/components/providers/model-picker'
import { downloadText } from '@/lib/download-text'
import { projects, type CodingTask, type Control, type Project, type TaskSummary } from '@/server/sandbox-projects'
import { ActionError, field, group, heading, note, useProjectAction, type Open } from './controls'
import { amount, isActive, receipt, totals } from './project-utils'

const { Button, Tabs } = ui
const taskKind = (t: TaskSummary) => t.testOnly ? 'Offline tests' : t.model || 'Coding agent'
const textBox = 'w-full min-w-0 resize-y rounded-md border border-[var(--es-edge-strong)] bg-[var(--es-hover)] px-3 py-2 text-[13px] leading-5 outline-none focus-visible:ring-2 focus-visible:ring-[var(--es-focus)]'
const opened = (t: TaskSummary) => new Date(t.createdAt).toLocaleString()
const statusColor = (t: TaskSummary) => t.status === 'passed' || t.status === 'accepted' ? 'text-emerald-500'
  : isActive(t) ? 'text-brand-primary-400' : 'text-brand-main-300'

export function StartTask({ project, open, latest, disabled }: {
  project: Project; open: Open; latest?: TaskSummary; disabled: boolean
}) {
  const [mode, setMode] = useState('agent')
  const [model, choose] = useState('')
  const [prompt, instruct] = useState('')
  const [limit, attempts] = useState(1)
  const start = useProjectAction((input: { testOnly: true } | { model: string; prompt: string; limit: number }, id) =>
    'testOnly' in input
      ? projects.test(project.projectId, project.version, id)
      : projects.start(project.projectId, project.version, input.model, input.prompt, input.limit, id),
  (task) => open(task.projectId, task.taskId))
  const busy = isActive(latest)
  return (
    <aside className="grid min-w-0 content-start gap-3">
      {!disabled && !busy && project.version === project.head ? (
        <Tabs value={mode} onValueChange={(value) => { setMode(value); start.reset() }}>
          <SlidingTabsList aria-label="Run a project">
            <SlidingTabsTrigger value="agent" disabled={start.isPending}>Coding agent</SlidingTabsTrigger>
            <SlidingTabsTrigger value="test" disabled={start.isPending}>Tests only</SlidingTabsTrigger>
          </SlidingTabsList>
        </Tabs>
      ) : <h2 className={heading}>Project tasks</h2>}
      {latest && (
        <button className="grid min-w-0 gap-1 rounded-md border border-[var(--es-edge)] p-3 text-left hover:bg-[var(--es-hover)]"
          onClick={() => open(project.projectId, latest.taskId)}>
          <span className={group}><History className="size-3.5" aria-hidden />
            {busy ? 'Rejoin task' : 'Last task'}<span className={`ml-auto capitalize ${statusColor(latest)}`}>{latest.status}</span>
          </span>
          <span className="truncate text-xs text-brand-main-300">v{latest.baseVersion} · {taskKind(latest)} · {opened(latest)}</span>
        </button>
      )}
      {project.version !== project.head ? (
        <p className={note}>Open the latest version or save a new version from this source to run a task.</p>
      ) : busy ? (
        <p className={note}>The task keeps running after you leave. Rejoin it to follow progress or cancel.</p>
      ) : !disabled && (mode === 'test' ? (
        <>
          <h2 className={heading}>Run tests on v{project.version}</h2>
          <code className="min-w-0 wrap-anywhere rounded-md border border-[var(--es-edge)] bg-[var(--es-hover)] p-3 font-mono text-[13px]">{project.runner === 'python' ? 'python3 -B' : 'node'} {project.testPath}</code>
          <p className={note}>Run the saved test file once in a fresh offline sandbox. This uses compute without a model call. Your files stay unchanged.</p>
          <ActionError error={start.error} />
          <Button size="sm" className="justify-self-start" onClick={() => start.mutate({ testOnly: true })} disabled={start.isPending}>
            <Play className="size-3.5" aria-hidden />{start.isPending ? 'Starting…' : 'Run tests'}
          </Button>
        </>
      ) : (
        <>
          <label className="grid min-w-0 gap-1.5">Task for v{project.version}
            <textarea className={textBox} rows={4} value={prompt} onChange={(e) => instruct(e.target.value)}
              placeholder="Fix the addition function and run both checks." maxLength={4000} disabled={start.isPending} />
          </label>
          <div className={`${group} justify-between`}>
            <ModelPicker value={model} onChange={choose} className="min-w-0" />
            <select aria-label="Maximum paid attempts" className={field} value={limit} onChange={(e) => attempts(Number(e.target.value))}>
              {[1, 2, 3].map((n) => <option key={n} value={n}>{n === 1 ? '1 attempt' : `Up to ${n} attempts`}</option>)}
            </select>
          </div>
          <p className={note}>The model receives the files, instructions and test feedback. Each attempt can incur model and compute charges. Tests run offline without provider keys.</p>
          <ActionError error={start.error} />
          <Button size="sm" className="justify-self-start" onClick={() => start.mutate({ model, prompt, limit })}
            disabled={start.isPending || !model || !prompt.trim()}>
            <Play className="size-3.5" aria-hidden />{start.isPending ? 'Starting…' : 'Start task'}
          </Button>
        </>
      ))}
    </aside>
  )
}

export function TaskHistory({ scope, projectId, open }: { scope: string; projectId: string; open: Open }) {
  const [offset, page] = useState(0)
  const history = useQuery({
    queryKey: ['sandbox-projects', scope, projectId, 'tasks', offset], gcTime: 0,
    queryFn: ({ signal }) => projects.history(projectId, offset, signal),
    refetchInterval: (q) => q.state.data?.tasks.some(isActive) ? 2500 : false,
  })
  if (history.error) return <ListError title="Could not load tasks" error={history.error} onRetry={history.refetch} />
  if (!history.data) return <SkelRows count={4} lines={1} label="Loading tasks" flush />
  if (!history.data.tasks.length) return <ListEmpty icon={History} title="No tasks" action={
    <button className={QUIET_BUTTON} onClick={() => open(projectId)}>Open source</button>
  }>Run tests or ask a coding agent to edit a saved version from the source view.</ListEmpty>
  return (
    <>
      {history.data.tasks.map((t) => (
        <button key={t.taskId} onClick={() => open(projectId, t.taskId)}
          className="es-rule-b flex w-full min-w-0 flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3 text-left hover:bg-[var(--es-hover)]">
          <span className={`w-24 capitalize ${statusColor(t)}`}>{t.status}</span>
          <span>v{t.baseVersion}</span>
          <span className="min-w-0 flex-1 basis-40 wrap-anywhere">{taskKind(t)}</span>
          <span className="font-mono text-xs text-brand-main-300">{t.taskId.slice(0, 8)}</span>
          <span className="text-brand-main-300 tabular-nums">{opened(t)}</span>
        </button>
      ))}
      {(offset > 0 || history.data.hasMore) && <div className={`${group} justify-end p-2`}>
        <button className={QUIET_BUTTON} onClick={() => page(offset - 20)} disabled={!offset}>Newer</button>
        <button className={QUIET_BUTTON} onClick={() => page(offset + 20)} disabled={!history.data.hasMore}>Older</button>
      </div>}
    </>
  )
}

function Receipt({ task }: { task: CodingTask }) {
  const costs = totals(task.attempts, task.testOnly)
  const pending = (isActive(task) && !task.attempts.length) ||
    task.attempts.some((a) => a.computeStatus === 'running' || a.computeStatus === 'pending')
  return (
    <section className="grid min-w-0 gap-3 border-t border-[var(--es-edge)] pt-4">
      <div className={`${group} justify-between`}>
        <h3 className={heading}>Cost receipt</h3>
        <button className={QUIET_BUTTON} onClick={() => downloadText(`task-${task.taskId}.json`, receipt(task), 'application/json')}>
          <Download aria-hidden />Receipt
        </button>
      </div>
      <dl className="grid min-w-0 gap-2 text-brand-main-200 tabular-nums">
        {[
          ['Compute before allowances', pending ? 'Pending' : amount(costs.settledComputeUsd)],
          ...(task.testOnly ? [['Model', 'Not used']] : [
            ['Model estimate', amount(costs.modelEstimateUsd)],
            ['Estimated usage value', amount(costs.estimatedTotalUsd)],
          ]),
        ].map(([label, value]) => <div key={label} className={`${group} justify-between`}><dt>{label}</dt><dd>{value}</dd></div>)}
      </dl>
      {task.attempts.map((a) => (
        <details key={a.number} className="min-w-0">
          <summary className="cursor-pointer wrap-anywhere">
            Attempt {a.number} · {a.outcome.replaceAll('_', ' ')}
          </summary>
          <div className={`${note} mt-2 grid min-w-0 gap-1`}>
            {!task.testOnly && <>
              <span>{a.provider ?? task.model} · {a.inputTokens ?? '–'} input / {a.outputTokens ?? '–'} output tokens</span>
              <span>Model estimate {amount(a.modelEstimateUsd)}</span>
            </>}
            {a.sandboxId && <span>
              Compute {a.computeStatus === 'settled' ? amount(a.settledComputeUsd) : a.computeStatus.replaceAll('_', ' ')}
              {a.computeStatus === 'settled' && a.computeSeconds != null && ` for ${a.computeSeconds}s`}
            </span>}
            {!!a.firstCommandMs && <span>First command {a.firstCommandMs} ms</span>}
            {!!a.workloadReadyMs && <span>Workload ready {a.workloadReadyMs} ms</span>}
            {a.sandboxId && <span className="font-mono text-xs">{a.sandboxId}</span>}
          </div>
        </details>
      ))}
      <p className="text-xs leading-5 text-brand-main-400">
        Includes failed attempts. Compute shows the value of runtime before allowances.{' '}
        {!task.testOnly && 'Model estimates use available catalog rates. '}
        Check Billing for actual charges.
      </p>
    </section>
  )
}

function Patch({ diff }: { diff: string }) {
  return (
    <pre aria-label="Proposed changes" className="max-h-[60vh] min-w-0 overflow-auto rounded-md border border-[var(--es-edge)] bg-brand-main-950 py-2 font-mono text-[13px] leading-[21px]">
      {diff.split('\n').map((line, i) => {
        const css = line.startsWith('+') ? 'bg-emerald-500/10 text-emerald-400 light:text-emerald-800'
          : line.startsWith('-') ? 'bg-red-500/10 text-red-400 light:text-red-800' : line.startsWith('@@') ? 'text-brand-main-300' : ''
        return <span key={i} className={`block min-h-[21px] w-max min-w-full px-3 ${css}`}>{line}</span>
      })}
    </pre>
  )
}

export function TaskDetail({ scope, project, taskId, open, canEdit }: {
  scope: string; project: Project; taskId: string; open: Open; canEdit: boolean
}) {
  const client = useQueryClient()
  const [message, setMessage] = useState('')
  const key = ['sandbox-projects', scope, project.projectId, 'task', taskId]
  const result = useQuery({
    queryKey: key, gcTime: 0,
    queryFn: ({ signal }) => projects.getTask(project.projectId, taskId, client.getQueryData<CodingTask>(key), signal),
    refetchInterval: (q) => isActive(q.state.data) ? 1200
      : q.state.data?.attempts.some((a) => a.computeStatus === 'pending') && q.state.data.finishedAt
        && Date.now() - Date.parse(q.state.data.finishedAt) < 60000 ? 5000 : false,
  })
  const control = useProjectAction((input: Control, id) => projects.control(project.projectId, taskId, input, id), (updated) => {
    setMessage('')
    void client.cancelQueries({ queryKey: key })
    client.setQueryData(key, updated)
    void client.invalidateQueries({ queryKey: ['sandbox-projects', scope, project.projectId, undefined], exact: true })
  })
  const t = result.data
  if (!t && result.error) return <ListError title="Could not reconnect to this task" error={result.error} onRetry={result.refetch} />
  if (!t) return <SkelRows count={5} label="Connecting to task" lines={1} flush />
  const live = isActive(t)
  return (
    <div className="flex min-w-0 flex-wrap items-start gap-6 p-4">
      <div className="grid min-w-0 flex-[2_1_30rem] gap-3">
        <div className={group}>
          <h2 className={heading}>{t.testOnly ? 'Tests' : 'Task'} on v{t.baseVersion}</h2>
          <span role="status" className={`capitalize ${statusColor(t)}`}>{t.status}</span>
          <button aria-label="Refresh task" className={`${QUIET_BUTTON} ml-auto`} onClick={() => void result.refetch()}><RefreshCw aria-hidden /></button>
          {canEdit && t.status === 'running' && <button className={QUIET_BUTTON} disabled={control.isPending}
            onClick={() => control.mutate({ action: 'cancel' })}><Square aria-hidden />Cancel task</button>}
        </div>
        {t.prompt && <p className="whitespace-pre-wrap wrap-anywhere">{t.prompt}</p>}
        <p className={note}>{taskKind(t)} · {!t.testOnly && <>{t.attempts.length} of {t.maxAttempts} attempts · </>}{opened(t)}</p>
        {result.error && <p role="alert" className={note}>Connection lost. Showing the last update while reconnecting.</p>}
        {canEdit && t.canSteer && <div className="flex min-w-0 flex-wrap gap-2">
          <input aria-label="Additional instructions" className={`${field} flex-1 basis-48`} value={message} maxLength={1000}
            placeholder="Guide the next attempt" onChange={(e) => setMessage(e.target.value)} />
          <Button size="sm" variant="outline" onClick={() => control.mutate({ action: 'steer', message })}
            disabled={control.isPending || !message.trim()}>Send guidance</Button>
        </div>}
        <ActionError error={control.error} />
        {t.testOnly ? null : t.diff ? (
          <>
            <div className={`${group} justify-between`}>
              <h3 className={heading}>Proposed changes</h3>
              <button className={QUIET_BUTTON} onClick={() => downloadText(`changes-${t.taskId}.patch`, t.diff!, 'text/plain;charset=utf-8')}>
                <Download aria-hidden />Patch
              </button>
            </div>
            <Patch diff={t.diff} />
            {t.status === 'passed' && (project.head !== t.baseVersion
              ? <p className={note}>The project has advanced to v{project.head}. Run a new task on that version to apply changes.</p>
              : canEdit && <Button size="sm" className="justify-self-start" disabled={control.isPending || !t.proposedDigest}
                onClick={() => control.mutate({ action: 'accept', proposedDigest: t.proposedDigest! })}>
                <Check aria-hidden className="size-4" />Accept as v{project.head + 1}
              </Button>)}
            {t.acceptedVersion && <button className={`${QUIET_BUTTON} justify-self-start`}
              onClick={() => open(project.projectId, undefined, t.acceptedVersion)}>View saved v{t.acceptedVersion}</button>}
          </>
        ) : <ListEmpty compact icon={FileDiff} title={live ? 'Waiting for an edit' : 'No proposed changes'}>
          {live ? 'You can leave this page and return from Tasks.' : 'The project source is unchanged.'}
        </ListEmpty>}
        {t.attempts.filter((a) => a.output).map((a) => <details key={a.number} open={a.number === t.attempts.length} className="min-w-0">
          <summary className="cursor-pointer text-brand-main-200">Test output · Attempt {a.number}</summary>
          <pre className="mt-2 max-h-56 overflow-auto rounded-md bg-brand-main-950 p-3 font-mono text-[13px]">{a.output}</pre>
        </details>)}
      </div>
      <aside className="grid min-w-0 flex-[1_1_18rem] gap-4">
        <h3 className={heading}>Timeline</h3>
        <ol className="grid min-w-0 gap-3">
          {t.events.map((event) => <li key={event.sequence} className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-3">
            <time dateTime={event.at} className="pt-0.5 font-mono text-xs text-brand-main-400">{new Date(event.at).toLocaleTimeString([], { hour12: false })}</time>
            <span className="leading-5 wrap-anywhere">{event.kind === 'steer' && 'Guidance · '}{event.message}</span>
          </li>)}
        </ol>
        <Receipt task={t} />
        <p className="font-mono text-xs text-brand-main-400 wrap-anywhere">{t.taskId}</p>
      </aside>
    </div>
  )
}
