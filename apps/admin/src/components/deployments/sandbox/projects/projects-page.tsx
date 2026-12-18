import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, ChevronRight, Download, FileCode2, FolderCode, Pencil, Trash2 } from 'lucide-react'
import { ui } from '@everstack/ui'
import { SkelRows, SlidingTabsList, SlidingTabsTrigger } from '@everstack/ui/rows'
import { SyntaxText } from '@/components/deployments/functions/function-code'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { PrimaryAction, QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { useSession } from '@/hooks/auth/use-auth'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { downloadText } from '@/lib/download-text'
import { replayBlock } from '@/lib/replay-privacy'
import { projects, type Project } from '@/server/sandbox-projects'
import { ConsoleConfirm } from '../console-panel'
import { timeAgo } from '../sandbox-model'
import { StartTask, TaskDetail, TaskHistory } from './coding-task'
import { ActionError, field, group, heading, note, useProjectAction, type Open } from './controls'
import { ProjectEditor } from './project-editor'
import { isActive, language } from './project-utils'

const { Tabs } = ui
const toolbar = `es-rule-b ${group} px-4 py-2`
type Location = { project?: string; task?: string; version?: number; open: Open }

export function ProjectsPage(props: Location) {
  const { data } = useSession()
  const scope = JSON.stringify([window.location.host, data?.user?.organizations?.[0]?.id, data?.user?.user?.id])
  return (
    <section key={JSON.stringify([scope, props.project, props.task, props.version])} {...replayBlock} aria-label="Coding projects" className="min-h-0 min-w-0 flex-1 overflow-auto text-[13px] text-brand-main-100">
      <Workspace {...props} scope={scope} />
    </section>
  )
}

function Workspace({ scope, project: id, task, version, open }: Location & { scope: string }) {
  const { can, isLoading } = usePermissions()
  const client = useQueryClient()
  const [editing, edit] = useState(false)
  const [deleting, remove] = useState(false)
  const project = useQuery({
    queryKey: ['sandbox-projects', scope, id, version], enabled: !!id && id !== 'new', gcTime: 0,
    queryFn: ({ signal }) => projects.get(id!, version, signal), refetchOnWindowFocus: !editing,
  })
  const saved = (p: Project) => {
    edit(false)
    client.setQueryData(['sandbox-projects', scope, p.projectId, undefined], p)
    open(p.projectId)
    void client.invalidateQueries({ queryKey: ['sandbox-projects', scope] })
  }
  const deleted = useProjectAction((p: Project) => projects.delete(p.projectId, p.head), () => open())
  if (!id) return <ProjectList scope={scope} open={open} create={can('resource:create')} />
  if (id === 'new') {
    if (isLoading) return <SkelRows count={3} lines={1} label="Checking permissions" flush />
    return can('resource:create') ? <ProjectEditor onCancel={() => open()} onSaved={saved} />
      : <ListEmpty icon={FolderCode} title="Project creation requires write access" />
  }
  if (project.error) return <ListError title="Could not load this project" error={project.error} onRetry={project.refetch} />
  const p = project.data
  if (!p) return <SkelRows count={4} lines={1} label="Loading project" flush />
  const canEdit = can('resource:edit')
  if (editing) return <ProjectEditor project={p} onSaved={saved} onCancel={() => edit(false)} />
  return (
    <>
      <div className={toolbar}>
        <button className={QUIET_BUTTON} onClick={() => open()}><ArrowLeft aria-hidden />Projects</button>
        <h1 className={`${heading} min-w-0 flex-1 basis-28`}>{p.name}</h1>
        <Tabs value={task ? 'tasks' : 'source'} onValueChange={(v) => open(id, v === 'tasks' ? 'history' : undefined)}>
          <SlidingTabsList aria-label="Project view">
            <SlidingTabsTrigger value="source">Source</SlidingTabsTrigger>
            <SlidingTabsTrigger value="tasks">Tasks</SlidingTabsTrigger>
          </SlidingTabsList>
        </Tabs>
        {!task && can('resource:delete') && <button className={QUIET_BUTTON} onClick={() => remove(true)} aria-label="Delete project"><Trash2 aria-hidden /></button>}
      </div>
      <ActionError error={deleted.error} />
      {!task ? <Source project={p} scope={scope} open={open} edit={canEdit ? () => edit(true) : undefined} />
        : task === 'history' ? <TaskHistory scope={scope} projectId={p.projectId} open={open} />
          : <>
            <div className="px-2 pt-2">
              <button className={QUIET_BUTTON} onClick={() => open(id, 'history')}><ArrowLeft aria-hidden />All tasks</button>
            </div>
            <TaskDetail scope={scope} project={p} taskId={task} open={open} canEdit={canEdit} />
          </>}
      <ConsoleConfirm open={deleting} pending={deleted.isPending} title="Delete this project?" confirmLabel="Delete project"
        description="This permanently deletes every version, task and patch. Recorded usage stays in the ledger."
        onCancel={() => remove(false)} onConfirm={() => { remove(false); deleted.mutate(p) }} />
    </>
  )
}

function ProjectList({ scope, open, create }: { scope: string; open: Open; create: boolean }) {
  const list = useQuery({ queryKey: ['sandbox-projects', scope], queryFn: ({ signal }) => projects.list(signal), gcTime: 0 })
  return (
    <>
      <div className={`${toolbar} justify-between`}>
        <h1 className={heading}>Coding projects</h1>
        {create && <PrimaryAction label="New project" onClick={() => open('new')} />}
      </div>
      {list.error ? <ListError title="Could not load projects" error={list.error} onRetry={list.refetch} />
        : !list.data ? <SkelRows count={5} lines={1} label="Loading projects" flush />
        : !list.data.length ? <ListEmpty icon={FolderCode} title="No coding projects">
          Save your source and tests, then give a coding agent a task. You can return later to review the changes and cost.
        </ListEmpty>
        : list.data.map((p) => <button key={p.projectId} onClick={() => open(p.projectId)}
          className="es-rule-b flex w-full min-w-0 flex-wrap items-center gap-3 px-4 py-3 text-left hover:bg-[var(--es-hover)]">
          <FolderCode className="size-4 shrink-0 text-brand-main-300" aria-hidden />
          <span className="min-w-0 flex-1 basis-40 font-medium wrap-anywhere">{p.name}</span>
          <span className="text-brand-main-300">{p.runner === 'node' ? 'Node.js' : 'Python'} · v{p.head}</span>
          <span className="text-brand-main-400">{timeAgo(p.savedAt)}</span>
          <ChevronRight className="size-3.5 shrink-0 text-brand-main-400" aria-hidden />
        </button>)}
    </>
  )
}

function Source({ project: p, scope, open, edit }: { project: Project; scope: string; open: Open; edit?: () => void }) {
  const [active, select] = useState(0)
  const file = p.files[active] ?? p.files[0]
  const recent = useQuery({
    queryKey: ['sandbox-projects', scope, p.projectId, 'tasks', 0], gcTime: 0,
    queryFn: ({ signal }) => projects.history(p.projectId, 0, signal),
    refetchInterval: (q) => isActive(q.state.data?.tasks[0]) ? 2500 : false,
  })
  return (
    <div className="flex min-w-0 flex-wrap items-start gap-6 p-4">
      <section className="grid min-w-0 flex-[2_1_30rem] gap-3">
        <div className={group}>
          <select aria-label="Project version" className={field} value={p.version}
            onChange={(e) => open(p.projectId, undefined, Number(e.target.value))}>
            {Array.from({ length: p.head }, (_, i) => <option key={i} value={p.head - i}>v{p.head - i}{i === 0 ? ' · Latest' : ''}</option>)}
          </select>
          <span className={note}>{p.runner === 'python' ? 'Python 3' : 'Node.js'} · {p.files.length} files</span>
          <div className={`${group} ml-auto`}>
            <button className={QUIET_BUTTON} onClick={() => downloadText(`project-${p.projectId}-v${p.version}.json`, JSON.stringify(p, null, 2), 'application/json')}>
              <Download aria-hidden />Source
            </button>
            {edit && <button className={QUIET_BUTTON} onClick={edit}><Pencil aria-hidden />Edit</button>}
          </div>
        </div>
        <div className="min-w-0 overflow-hidden rounded-md border border-[var(--es-edge)] bg-brand-main-950">
          <div className={`${group} es-rule-b bg-[var(--es-hover)] px-2 py-1`}>
            <FileCode2 aria-hidden className="size-4 shrink-0 text-brand-main-300" />
            <select aria-label="Source file" className="h-8 min-w-0 flex-1 truncate bg-transparent font-mono text-[13px]"
              value={active} onChange={(e) => select(Number(e.target.value))}>
              {p.files.map((f, i) => <option key={f.path} value={i}>{f.path}</option>)}
            </select>
          </div>
          <pre className="max-h-[55vh] min-h-44 max-w-full overflow-auto p-3 font-mono text-[14px] leading-[22px]">
            <SyntaxText text={file.content ?? ''} language={language(file.path)} />
          </pre>
        </div>
        <p className={note}>Test entry <code>{p.testPath}</code> · Saved {new Date(p.savedAt).toLocaleString()}</p>
      </section>
      <div className="min-w-0 flex-[1_1_18rem]">
        {recent.error ? <ListError title="Could not load recent tasks" error={recent.error} onRetry={recent.refetch} />
          : <StartTask project={p} open={open} latest={recent.data?.tasks[0]} disabled={!edit || !recent.data} />}
      </div>
    </div>
  )
}
