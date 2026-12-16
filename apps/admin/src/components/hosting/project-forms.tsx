import { useState, type ReactNode } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { replayBlock } from '@/lib/replay-privacy'
import {
  deleteProject, removeResource, renameProject, type Environment, type ProjectError,
} from '@/server/hosting-projects'
import { kinds, validName } from './project-model'
import { useProjectChange } from './use-projects'
import './project.css'

const { Dialog, DialogContent, DialogTitle, DialogDescription } = ui

export function ProjectForm({ title, description, children, busy, error, onClose, onSubmit, submit, disabled, danger }: {
  title: string
  description: ReactNode
  children: ReactNode
  busy: boolean
  error?: ProjectError
  onClose: () => void
  onSubmit: () => void
  submit?: string
  disabled?: boolean
  danger?: boolean
}) {
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent showCloseButton={false} className="project-form sm:max-w-[420px]" {...replayBlock}>
        <DialogTitle>{title}</DialogTitle>
        <DialogDescription className="text-[13px] leading-5 text-brand-main-300">{description}</DialogDescription>
        <form onSubmit={(event) => {
          event.preventDefault()
          if (!busy && submit && !disabled && !error?.review) onSubmit()
        }}>
          <fieldset disabled={busy} aria-busy={busy} className="grid min-w-0 gap-3">
            {children}
            {error && !error.review && <p role="alert" className="text-danger">{error.message}</p>}
            <div className="mt-1 flex flex-wrap items-center justify-end gap-2">
              <button type="button" className="project-cancel" onClick={onClose}>Cancel</button>
              {busy ? <span role="status">Saving…</span> : submit && (
                <button className="hosting-control" disabled={disabled} data-danger={danger || undefined}
                  type={error?.review ? 'button' : 'submit'} onClick={error?.review ? onSubmit : undefined}>
                  {submit}
                </button>
              )}
            </div>
          </fieldset>
        </form>
      </DialogContent>
    </Dialog>
  )
}

export function ProjectName({ name, onName, label = 'Project name' }: {
  name: string; onName: (value: string) => void; label?: string
}) {
  return (
    <label className="grid gap-1.5">
      {label}
      <input className="project-field" required value={name} autoComplete="off"
        onChange={(event) => onName(event.target.value)} />
      {!!name && !validName(name) && <span className="text-danger">Use a shorter name without control characters.</span>}
    </label>
  )
}

export type Edit = 'Rename project' | 'Remove resource' | 'Delete project'

export function EditProject({ environment, action, onClose }: {
  environment: Environment; action: Edit; onClose: () => void
}) {
  const navigate = useNavigate()
  // Confirm against the revision shown when the dialog opened, even if
  // a background refetch has since updated the page.
  const [{ project, components }] = useState(environment)
  const rename = action === 'Rename project'
  const remove = action === 'Remove resource'
  const [text, setText] = useState(rename ? project.name : '')
  const [component, setComponent] = useState(components[0]?.id)
  const change = useProjectChange()
  const reload = change.error && ['changed', 'missing', 'unknown', 'denied'].includes(change.error.reason ?? '')
  const invalid = rename ? !validName(text) : remove ? !component : text !== project.name
  const save = () => {
    if (reload) {
      change.refresh(project.slug)
      onClose()
      return
    }
    if (invalid) return
    void change.run(async (signal) => {
      let updated
      if (rename) updated = await renameProject(project, text.trim(), signal)
      else if (remove) await removeResource(project, component, signal)
      else await deleteProject(project, signal)
      if (signal.aborted) return
      change.refresh(rename || remove ? project.slug : undefined)
      onClose()
      if (!rename && !remove) void navigate({ to: '/hosting' })
      else if (updated && updated.slug !== project.slug) {
        void navigate({ to: '/hosting/$project/production', params: { project: updated.slug }, replace: true })
      }
    })
  }
  return (
    <ProjectForm title={action} description={rename ? 'Change the project’s display name.'
      : remove ? 'This only removes the resource from Production. It keeps running and its links stay in place.'
        : 'This removes the project and its production access rules. Apps, workers, sandboxes and databases stay and keep running.'}
      error={change.error} busy={change.busy} onClose={onClose} onSubmit={save} danger={!rename && !reload}
      submit={reload ? 'Reload project' : action} disabled={!reload && invalid}>
      {remove ? (
        <label className="grid gap-1.5">
          Resource in {project.name}
          <select className="project-field" value={component} onChange={(event) => { change.clear(); setComponent(event.target.value) }}>
            {components.map((item) => <option key={item.id} value={item.id}>{item.name} ({kinds[item.kind]}, {item.slug})</option>)}
          </select>
        </label>
      ) : (
        <ProjectName name={text} label={rename ? undefined : 'Type ' + project.name + ' to delete this project'}
          onName={(value) => { if (!reload) change.clear(); setText(value) }} />
      )}
    </ProjectForm>
  )
}
