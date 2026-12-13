import { useRef, useState } from 'react'
import { useBlocker } from '@tanstack/react-router'
import { FileCode2, FilePlus2, FileText, FlaskConical, FolderUp, LockKeyhole, Pencil, Trash2 } from 'lucide-react'
import { ui } from '@everstack/ui'
import { CodeInput } from '@/components/deployments/functions/function-code'
import { QUIET_BUTTON, QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { cn } from '@/lib/utils'
import { projects, type Project, type ProjectDraft, type Runner, type SourceFile } from '@/server/sandbox-projects'
import { ConsoleConfirm } from '../console-panel'
import { ActionError, useProjectAction } from './controls'
import { draftIssue, language, maxBytes, maxFiles, readFiles, sourceBytes, starter } from './project-utils'

const { Button, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } = ui
const label = 'grid min-w-0 gap-1.5 text-xs text-brand-main-300'
const control = 'h-8 w-full min-w-0 text-[13px] text-brand-main-50'

function supportsTest(runner: Runner, path: string) {
  return language(path) === (runner === 'node' ? 'javascript' : 'python')
}

// Preserve the test's identity while renaming, including while its path is
// empty or temporarily collides with another file.
function editState({ name, runner, files, testPath }: ProjectDraft) {
  return { name, runner, files, testIndex: files.findIndex((file) => file.path === testPath) }
}

function FileList({ files, index, testIndex, select, onAdd, onImport, reading }: {
  files: SourceFile[]
  index: number
  testIndex: number
  select: (index: number) => void
  onAdd: () => void
  onImport: (files: File[]) => void
  reading: boolean
}) {
  const picker = useRef<HTMLInputElement>(null)
  return (
    <div className="flex min-w-0 flex-col border-b border-[var(--es-edge)] @2xl/project:border-r @2xl/project:border-b-0">
      <div className="flex h-10 items-center gap-0.5 px-2">
        <h2 className="mr-auto pl-1 text-xs font-medium text-brand-main-200">Files</h2>
        <QuietIconButton label="Add file" disabled={files.length >= maxFiles}
          icon={<FilePlus2 className="size-3.5" />} onClick={onAdd} />
        <input hidden type="file" multiple ref={picker} aria-label="Import project files"
          accept=".py,.js,.cjs,.mjs,.json,.txt,.csv,.md"
          onChange={(e) => { onImport(Array.from(e.target.files ?? [])); e.target.value = '' }} />
        <button type="button" className={cn(QUIET_BUTTON, 'px-1.5 text-xs')} disabled={files.length >= maxFiles}
          onClick={() => picker.current?.click()}><FolderUp aria-hidden />{reading ? 'Reading…' : 'Import files'}</button>
      </div>
      <div role="group" aria-label="Project files"
        className="flex max-h-80 min-w-0 gap-1 overflow-auto px-2 pb-2 @2xl/project:flex-col @2xl/project:gap-0.5">
        {files.map((file, i) => {
          const test = testIndex === i
          const Mark = test ? FlaskConical : language(file.path) ? FileCode2 : FileText
          return (
            <button type="button" key={i} aria-pressed={i === index} onClick={() => select(i)}
              className="flex h-8 min-w-0 shrink-0 items-center gap-2 rounded-md px-2 text-left text-xs text-brand-main-300 outline-none hover:bg-[var(--es-hover)] focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--es-focus)] aria-pressed:bg-[var(--es-press)] aria-pressed:text-brand-main-50">
              <Mark aria-hidden className="size-3.5 shrink-0 text-brand-main-400" />
              <span className="min-w-0 max-w-52 flex-1 truncate font-mono">{file.path || 'Untitled'}</span>
              {test && <span className="shrink-0 text-[11px] text-brand-main-300">Test</span>}
            </button>
          )
        })}
      </div>
    </div>
  )
}

export function ProjectEditor({ project: initial, onSaved, onCancel }: {
  project?: Project
  onSaved: (p: Project) => void
  onCancel: () => void
}) {
  const [project] = useState(initial)
  const [state, setState] = useState(() => editState(project ?? starter('python')))
  const { name, files, runner, testIndex } = state
  const [index, select] = useState(0)
  const [fileError, setFileError] = useState(false)
  const [reading, setReading] = useState(false)
  const [confirm, setConfirm] = useState<'discard' | 'remove'>()
  const pathInput = useRef<HTMLInputElement>(null)
  const file = files[index]
  const dirty = useRef(false)
  const blocker = useBlocker({
    shouldBlockFn: () => dirty.current, enableBeforeUnload: () => dirty.current, withResolver: true,
  })
  const save = useProjectAction((data: ProjectDraft, id) => projects.save(data, id, project), (p) => {
    dirty.current = false
    onSaved(p)
  })
  const busy = save.isPending || reading
  const draft = { name, files, runner, testPath: files[testIndex]?.path ?? '' }
  const issue = draftIssue(draft)
  const bytes = sourceBytes(files)
  const sample = !project && JSON.stringify(files) === JSON.stringify(starter(runner).files)

  function update(changes: Partial<typeof state>) {
    dirty.current = true
    save.reset()
    setFileError(false)
    setState({ ...state, ...changes })
  }
  function changeRunner(next: Runner) {
    if (sample) {
      select(0)
      update({ ...editState(starter(next)), name })
    } else {
      update({ runner: next, testIndex: files.findIndex((f) => supportsTest(next, f.path) && /(^|\/)test[._]|\.test\./i.test(f.path)) })
    }
  }
  function edit(changes: Partial<SourceFile>) {
    update({ files: files.map((f, i) => i === index ? { ...f, ...changes } : f) })
  }
  async function pick(input: File[]) {
    if (!input.length) return
    setFileError(false)
    setReading(true)
    try {
      const added = await readFiles(input)
      const combined = sample ? added : [...files, ...added]
      if (combined.length > maxFiles || sourceBytes(combined) > maxBytes ||
        new Set(combined.map((f) => f.path)).size !== combined.length) throw new Error()
      const test = combined.findIndex((f) => supportsTest(runner, f.path) && /(^test[._]|\.test\.)/i.test(f.path))
      select(sample ? 0 : files.length)
      update({ files: combined, testIndex: sample || testIndex < 0 ? test : testIndex })
    } catch {
      setFileError(true)
    } finally {
      setReading(false)
    }
  }
  return (
    <div className="@container/project mx-auto w-full min-w-0 max-w-6xl px-4 py-5 md:px-6">
      <header className="mb-5 grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 gap-y-1">
        <h1 className="font-head text-lg font-semibold tracking-tight text-brand-main-50 @sm/project:text-xl">
          {project ? `Edit version ${project.version}` : 'New project'}
        </h1>
        <div className="col-start-2 row-start-1 flex items-center gap-1 @2xl/project:row-span-2 @2xl/project:gap-2">
          <button type="button" className={QUIET_BUTTON} disabled={busy}
            onClick={() => dirty.current ? setConfirm('discard') : onCancel()}>Discard</button>
          <Button size="sm" disabled={busy || !!issue} onClick={() => save.mutate(draft)}>
            {save.isPending ? 'Saving…' : project ? `Save as v${project.head + 1}` : 'Save project'}
          </Button>
        </div>
        <p className="col-span-2 text-[13px] text-brand-main-300 @2xl/project:col-span-1">
          {project ? 'Saving creates a new version. Previous versions stay available.'
            : 'Save your source and tests, then give a coding agent a task.'}
        </p>
      </header>
      <fieldset disabled={busy} className="grid min-w-0 gap-4">
        <div className="grid min-w-0 grid-cols-1 gap-3 @min-[19rem]/project:grid-cols-2 @2xl/project:grid-cols-[minmax(0,1.6fr)_minmax(0,0.85fr)_minmax(0,1fr)]">
          <label className={cn(label, '@min-[19rem]/project:col-span-2 @2xl/project:col-span-1')}>Project name
            <Input className={control} value={name} placeholder="e.g. Number tools" maxLength={80}
              disabled={!!project || busy} onChange={(e) => update({ name: e.target.value })} />
          </label>
          <div className={label}>
            <span>Runtime</span>
            <Select value={runner} disabled={busy} onValueChange={(next) => changeRunner(next as Runner)}>
              <SelectTrigger aria-label="Runtime" className={control}><SelectValue /></SelectTrigger>
              <SelectContent>
                <SelectItem value="python">Python 3</SelectItem>
                <SelectItem value="node">Node.js</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className={label}>
            <span>Test entry</span>
            <Select value={testIndex < 0 ? '' : String(testIndex)} disabled={busy}
              onValueChange={(next) => update({ testIndex: Number(next) })}>
              <SelectTrigger aria-label="Test entry" className={cn(control, 'font-mono')}>
                <SelectValue placeholder="Choose a test file" />
              </SelectTrigger>
              <SelectContent>
                {files.map((f, i) => (
                  <SelectItem key={i} value={String(i)} disabled={!supportsTest(runner, f.path)}>
                    {f.path || 'Untitled'}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </div>
        </div>
        <section aria-label="Source editor" className="min-w-0 overflow-hidden rounded-lg border border-[var(--es-edge-strong)]">
          <div className="grid min-w-0 grid-cols-1 @2xl/project:grid-cols-[14rem_minmax(0,1fr)]">
            <FileList files={files} index={index} select={select} testIndex={testIndex} onImport={pick} reading={reading}
              onAdd={() => {
                select(files.length)
                update({ files: [...files, { path: '', content: '' }] })
                pathInput.current?.focus()
              }} />
            <div className="min-w-0 bg-brand-main-950">
              <div className="es-rule-b flex h-10 min-w-0 items-center gap-1 bg-[var(--es-hover)] px-2">
                <input ref={pathInput} aria-label="Relative path" value={file.path} maxLength={160} spellCheck={false}
                  className="h-7 min-w-0 flex-1 rounded bg-transparent px-2 font-mono text-xs text-brand-main-100 outline-none hover:bg-[var(--es-hover)] focus:bg-[var(--es-control-bg)] focus:ring-1 focus:ring-[var(--es-focus)]"
                  placeholder={runner === 'node' ? 'src/example.js' : 'src/example.py'}
                  onChange={(e) => edit({ path: e.target.value })} />
                <QuietIconButton label="Rename file" icon={<Pencil className="size-3.5" />}
                  onClick={() => { pathInput.current?.focus(); pathInput.current?.select() }} />
                <QuietIconButton label="Remove file" disabled={files.length < 2}
                  onClick={() => setConfirm('remove')} icon={<Trash2 className="size-3.5" />} />
              </div>
              <CodeInput key={index} embedded file={file.path || 'Untitled'} label="Project source" rows={14}
                language={language(file.path)} value={file.content} onChange={(content) => edit({ content })} />
            </div>
          </div>
          <div className="es-rule-t flex min-h-9 flex-wrap items-center justify-between gap-2 px-3 py-2 text-xs text-brand-main-300">
            <span className="flex min-w-0 items-center gap-1.5">
              <LockKeyhole aria-hidden className="size-3.5 shrink-0" />
              The agent can edit source files. The test entry stays locked.
            </span>
            <span className={cn('tabular-nums', bytes > maxBytes && 'text-danger')}>
              {files.length} / {maxFiles} files · {bytes < 1024 ? `${bytes} B` : `${(bytes / 1024).toFixed(1)} KiB`} / 48 KiB
            </span>
          </div>
        </section>
      </fieldset>
      <div className="mt-3 grid gap-1 text-xs leading-5 text-brand-main-300">
        <ActionError error={save.error} />
        {fileError && <p role="alert" className="text-danger">Choose UTF-8 text files with unique names. The project can hold 24 files, up to 24 KiB each and 48 KiB total.</p>}
        {issue && (name || project) && <p role="status" className="text-warning">{issue}</p>}
        {sample && <p>The sample has a failing addition test. Edit the code or import files to replace both samples.</p>}
        <p>Tests run offline with the standard library. Keep secrets out of your files.</p>
      </div>
      <ConsoleConfirm open={confirm === 'remove'} title="Remove this file?" description="It will be omitted from the next version." confirmLabel="Remove file"
        onCancel={() => setConfirm(undefined)} onConfirm={() => {
          update({ files: files.filter((_, i) => i !== index),
            testIndex: testIndex === index ? -1 : testIndex > index ? testIndex - 1 : testIndex })
          select(Math.min(index, files.length - 2))
          setConfirm(undefined)
        }} />
      <ConsoleConfirm open={confirm === 'discard' || blocker.status === 'blocked'} title="Discard these changes?" description="Unsaved source edits will be lost."
        confirmLabel="Discard changes" onCancel={() => {
          setConfirm(undefined)
          if (blocker.status === 'blocked') blocker.reset()
        }}
        onConfirm={() => {
          dirty.current = false
          if (blocker.status === 'blocked') blocker.proceed()
          else onCancel()
        }} />
    </div>
  )
}
