import { useId, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { ui } from '@everstack/ui'
import { replayBlock } from '@/lib/replay-privacy'
import {
  deleteProject, removeResource, renameProject, type Environment, type ProjectError, type Review,
} from '@/server/hosting-projects'
import { kinds, validName } from './project-model'
import { useProjectChange } from './use-projects'
import './project.css'

const { Dialog, DialogContent, DialogTitle, DialogDescription, PopoverContent } = ui

export type FormOrigin = { trigger?: RefObject<HTMLButtonElement | null>; onClose: () => void }

const reviewLabels = {
  cron: 'Scheduled job', webhook: 'Incoming webhook', linked_app: 'Linked app', production_database: 'Production database',
}

export function ReviewList({ review, changed, removal }: { review: Review; changed: boolean; removal?: 'app' | 'project' }) {
  const heading = useRef<HTMLHeadingElement>(null)
  useLayoutEffect(() => { heading.current?.focus() }, [review])
  return (
    <section {...replayBlock} className="grid gap-2">
      <h3 ref={heading} tabIndex={-1} className="font-medium outline-none" role="alert">
        {changed ? 'The list changed. Review it again.' : removal ? 'Review database access' : 'Review what will keep running'}
      </h3>
      {removal && !!review.automations.length && <p>{removal === 'app'
        ? 'After removal, members can open a shell on this app. It can still reach these production databases.'
        : 'After deletion, members can open a shell on these apps. The apps can still reach these production databases.'}</p>}
      {!!review.automations.length && <ul className="project-scroll" tabIndex={0}
        aria-label={removal ? 'Production databases' : 'Jobs, webhooks and linked apps'}>
        {review.automations.map((item) => (
          <li key={item.kind + '/' + item.id} className="grid gap-1 p-2.5">
            <span className="text-xs text-brand-main-300">
              {reviewLabels[item.kind]}
              {' · '}{item.sandbox_id || item.id}
            </span>
            <bdi className="font-medium">{item.name}</bdi>
            {item.schedule && <code>{item.schedule}</code>}
            {item.command && <pre className="whitespace-pre-wrap text-xs leading-5">{item.command}</pre>}
          </li>
        ))}
      </ul>}
      {!review.automations.length && <p>{removal ? 'There are no remaining production databases to review.'
        : 'There are no remaining jobs, webhooks or linked apps to review.'}</p>}
    </section>
  )
}

export function ProjectForm({ title, mark, description, children, busy, error, trigger, onClose, onSubmit, submit, disabled, danger, machineId }: FormOrigin & {
  title: string
  mark?: ReactNode
  description: ReactNode
  children: ReactNode
  busy: boolean
  error?: ProjectError
  onSubmit: () => void
  submit?: string
  disabled?: boolean
  danger?: boolean
  machineId?: string
}) {
  const heading = useId()
  const dismiss = (event: Event) => {
    event.preventDefault()
    if (!busy) onClose()
  }
  const restore = (event: Event) => {
    if (!trigger?.current?.isConnected) return
    event.preventDefault()
    trigger.current.focus()
  }
  const cancel = <button type="button" className="project-cancel" onClick={onClose}>Cancel</button>
  const form = (
    <form onSubmit={(event) => {
      event.preventDefault()
      if (!busy && submit && !disabled && !error?.review) onSubmit()
    }}>
      <fieldset disabled={busy} aria-busy={busy} className="grid min-w-0 gap-3">
        {children}
        {error && !error.review && <p role="alert" className="text-danger">
          {error.message}
          {machineId && error.reason === 'volume' && <> <Link to="/deployments/sandboxes/$sandboxId/settings"
            params={{ sandboxId: machineId }} hash="storage" target="_blank" rel="noreferrer" className="underline">
            Machine storage settings<span className="sr-only"> (opens in a new tab)</span>
          </Link></>}
        </p>}
        <div className={mark ? 'flex flex-wrap items-center gap-2' : 'mt-1 flex flex-wrap items-center justify-end gap-2'}>
          {!mark && cancel}
          {busy ? <span role="status">Saving…</span> : submit && (
            <button className="hosting-control" disabled={disabled} data-danger={danger || undefined}
              type={error?.review ? 'button' : 'submit'} onClick={error?.review ? onSubmit : undefined}>
              {submit}
            </button>
          )}
          {mark && cancel}
        </div>
      </fieldset>
    </form>
  )
  if (mark) return (
    <PopoverContent align="end" sideOffset={6} collisionPadding={12} className="project-form project-placement"
      aria-labelledby={heading} onPointerDownOutside={dismiss} onEscapeKeyDown={dismiss} onCloseAutoFocus={restore} {...replayBlock}>
      <h2 id={heading} className="flex items-center gap-2 font-medium">{mark}{title}</h2>
      <p className="sr-only">{description}</p>
      {form}
    </PopoverContent>
  )
  return (
    <Dialog open onOpenChange={(open) => { if (!open && !busy) onClose() }}>
      <DialogContent showCloseButton={false} className="project-form sm:max-w-[420px]" {...replayBlock}
        onCloseAutoFocus={restore}>
        <DialogTitle>{title}</DialogTitle>
        <DialogDescription className="text-[13px] leading-5 text-brand-main-300">{description}</DialogDescription>
        {form}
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
      {!!name && !validName(name) && <span className="text-danger">
        {name.trim() ? 'Use a shorter name without control characters.' : 'Enter a name.'}
      </span>}
    </label>
  )
}

export type Edit = 'Rename project' | 'Remove resource' | 'Delete project'

export function EditProject({ environment, action, trigger, onClose }: FormOrigin & {
  environment: Environment; action: Edit
}) {
  const navigate = useNavigate()
  // Confirm against the revision shown when the dialog opened, even if
  // a background refetch has since updated the page.
  const [{ project, components }] = useState(environment)
  const rename = action === 'Rename project'
  const remove = action === 'Remove resource'
  const [text, setText] = useState(rename ? project.name : '')
  const [component, setComponent] = useState(components[0]?.id)
  const [confirmed, setConfirmed] = useState(false)
  const change = useProjectChange()
  const review = change.error?.review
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
      setConfirmed(!!review)
      let updated
      if (rename) updated = await renameProject(project, text.trim(), signal)
      else if (remove) await removeResource(project, component, signal, review?.fingerprint)
      else await deleteProject(project, signal, review?.fingerprint)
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
      error={change.error} busy={change.busy} trigger={trigger} onClose={onClose} onSubmit={save} danger={!rename && !reload}
      submit={reload ? 'Reload project' : review ? remove ? 'Confirm and remove' : 'Confirm and delete' : action}
      disabled={!reload && invalid}>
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
      {review && <ReviewList review={review} changed={confirmed} removal={remove ? 'app' : 'project'} />}
    </ProjectForm>
  )
}
