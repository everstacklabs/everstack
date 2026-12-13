import { useRef, useState } from 'react'
import { useBlocker } from '@tanstack/react-router'
import { FilePlus2, FolderOpen, Trash2 } from 'lucide-react'
import { ui } from '@everstack/ui'
import { CodeInput } from '@/components/deployments/functions/function-code'
import { QUIET_BUTTON } from '@/components/layout/shell/toolbar-controls'
import { projects, type Project, type ProjectDraft, type Runner } from '@/server/sandbox-projects'
import { ConsoleConfirm } from '../console-panel'
import { ActionError, field, group, heading, note, useProjectAction } from './controls'
import { draftIssue, language, readFiles, starter } from './project-utils'

const { Button } = ui

export function ProjectEditor({ project: initial, onSaved, onCancel }: {
  project?: Project
  onSaved: (p: Project) => void
  onCancel: () => void
}) {
  const [project] = useState(initial)
  const [draft, setDraft] = useState<ProjectDraft>(() => project ?? starter('python'))
  const [index, select] = useState(0)
  const [fileError, setFileError] = useState(false)
  const [reading, setReading] = useState(false)
  const [remove, setRemove] = useState(false)
  const picker = useRef<HTMLInputElement>(null)
  const file = draft.files[index]
  const dirty = useRef(false)
  const blocker = useBlocker({
    shouldBlockFn: () => dirty.current, enableBeforeUnload: () => dirty.current, withResolver: true,
  })
  const save = useProjectAction((data: ProjectDraft, id) => projects.save(data, id, project), (p) => {
    dirty.current = false
    onSaved(p)
  })
  const busy = save.isPending || reading
  function update(changes: Partial<ProjectDraft>) {
    dirty.current = true
    save.reset()
    setDraft({ ...draft, ...changes })
  }
  function changeRunner(runner: Runner) {
    const old = starter(draft.runner)
    if (!project && JSON.stringify(draft.files) === JSON.stringify(old.files)) {
      select(0)
      update({ ...starter(runner), name: draft.name })
    } else {
      const lang = runner === 'python' ? 'python' : 'javascript'
      update({ runner, testPath: draft.files.find((f) => language(f.path) === lang)?.path ?? '' })
    }
  }
  function edit(path: string, content: string) {
    update({ files: draft.files.map((f, i) => i === index ? { path, content } : f),
      testPath: draft.testPath === file.path ? path : draft.testPath })
  }
  async function pick(input: File[]) {
    if (!input.length) return
    setFileError(false)
    setReading(true)
    try {
      const files = await readFiles(input)
      const pristine = !project && JSON.stringify(draft.files) === JSON.stringify(starter(draft.runner).files)
      const combined = pristine ? files : [...draft.files, ...files]
      if (combined.length > 24 || new Set(combined.map((f) => f.path)).size !== combined.length) throw new Error()
      const test = files.find((f) => /(^test[._]|\.test\.)/i.test(f.path))
      select(pristine ? 0 : draft.files.length)
      update({ files: combined, testPath: pristine ? test?.path ?? '' : draft.testPath })
    } catch {
      setFileError(true)
    } finally {
      setReading(false)
    }
  }
  const issue = draftIssue(draft)
  return (
    <div className="mx-auto grid w-full max-w-5xl min-w-0 gap-4 p-4">
      <div className={group}>
        <h2 className={heading}>{project ? `Edit v${project.version}` : 'New project'}</h2>
        <div className="ml-auto flex flex-wrap items-center gap-1">
          <button type="button" className={QUIET_BUTTON} disabled={busy} onClick={() => { dirty.current = false; onCancel() }}>Discard</button>
          <Button size="sm" disabled={busy || !!issue} onClick={() => save.mutate(draft)}>
            {save.isPending ? 'Saving…' : project ? `Save as v${project.head + 1}` : 'Save project'}
          </Button>
        </div>
      </div>
      <fieldset disabled={busy} className="grid min-w-0 gap-4">
        <div className="grid min-w-0 gap-3 [grid-template-columns:repeat(auto-fit,minmax(min(100%,12rem),1fr))]">
          <label className="grid min-w-0 gap-1.5">Project name
            <input className={field} value={draft.name} placeholder="Number tools" maxLength={80}
              disabled={!!project} onChange={(e) => update({ name: e.target.value })} />
          </label>
          <label className="grid min-w-0 gap-1.5">Runtime
            <select className={field} value={draft.runner} onChange={(e) => changeRunner(e.target.value as Runner)}>
              <option value="python">Python 3</option><option value="node">Node.js</option>
            </select>
          </label>
          <label className="grid min-w-0 gap-1.5">Test entry
            <select className={field} value={draft.testPath} onChange={(e) => update({ testPath: e.target.value })}>
              <option value="">Choose a test file</option>
              {draft.files.map((f, i) => <option key={i} value={f.path}>{f.path}</option>)}
            </select>
          </label>
        </div>
        <div className={group}>
          <select aria-label="Selected file" className={`${field} flex-1 basis-36 font-mono`} value={index} onChange={(e) => select(Number(e.target.value))}>
            {draft.files.map((f, i) => <option key={i} value={i}>{f.path || 'Untitled'}</option>)}
          </select>
          <div className={group}>
            <button type="button" className={QUIET_BUTTON} disabled={draft.files.length >= 24} onClick={() => {
              select(draft.files.length)
              update({ files: [...draft.files, { path: '', content: '' }] })
            }}><FilePlus2 aria-hidden />Add file</button>
            <input hidden type="file" multiple ref={picker} aria-label="Import project files" accept=".py,.js,.cjs,.mjs,.json,.txt,.csv,.md"
              onChange={(e) => { void pick(Array.from(e.target.files ?? [])); e.target.value = '' }} />
            <button type="button" className={QUIET_BUTTON} onClick={() => picker.current?.click()}><FolderOpen aria-hidden />Import files</button>
            <button type="button" className={QUIET_BUTTON} disabled={draft.files.length < 2} onClick={() => setRemove(true)} aria-label="Remove file"><Trash2 aria-hidden /></button>
          </div>
        </div>
        {fileError && <p role="alert" className={note}>Choose up to 24 UTF-8 source or text files with unique names. Keep each under 24 KiB and the total under 48 KiB.</p>}
        <label className="grid min-w-0 gap-1.5">Relative path
          <input className={`${field} font-mono`} maxLength={160} value={file.path}
            placeholder="src/example.py" onChange={(e) => edit(e.target.value, file.content)} />
        </label>
        <CodeInput key={index} file={file.path || 'Untitled'} label="Project source" rows={13} language={language(file.path)}
          value={file.content} onChange={(content) => edit(file.path, content)} />
      </fieldset>
      <div className="grid gap-1">
        <ActionError error={save.error} />
        {issue && (draft.name || project) && <p className={note}>{issue}</p>}
        <p className={note}>
          {!project && 'Try the two sample files or replace them by importing your own. '}
          Save up to 24 text files, 48 KiB total. Keep secrets out of the project.
          The agent can edit existing files except the test entry. Tests run offline with the standard library.
        </p>
      </div>
      <ConsoleConfirm open={remove} title="Remove this file?" description="It will be omitted from the next version." confirmLabel="Remove file"
        onCancel={() => setRemove(false)} onConfirm={() => {
          update({ files: draft.files.filter((_, i) => i !== index), testPath: draft.testPath === file.path ? '' : draft.testPath })
          select(0)
          setRemove(false)
        }} />
      <ConsoleConfirm open={blocker.status === 'blocked'} title="Discard these changes?" description="Unsaved source edits will be lost."
        confirmLabel="Discard changes" onCancel={() => { if (blocker.status === 'blocked') blocker.reset() }}
        onConfirm={() => { dirty.current = false; if (blocker.status === 'blocked') blocker.proceed() }} />
    </div>
  )
}
