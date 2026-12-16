import { useLayoutEffect, useRef, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Check } from 'lucide-react'
import { replayBlock } from '@/lib/replay-privacy'
import {
  createProject, placeResource, ProjectError, readProduction,
  type Environment, type Inventory, type Project, type Resource, type Review,
} from '@/server/hosting-projects'
import { containsResource, kinds, placement, suggestedApps, validName } from './project-model'
import { ProjectForm, ProjectName } from './project-forms'
import { useProjectChange, useUnplaced } from './use-projects'

type Batch = { project: Project; taken: Set<string>; added: Resource[]; remaining: Resource[] }

function ReviewList({ review, changed }: { review: Review; changed: boolean }) {
  const heading = useRef<HTMLHeadingElement>(null)
  useLayoutEffect(() => { heading.current?.focus() }, [review])
  return (
    <section {...replayBlock} className="grid gap-2">
      <h3 ref={heading} tabIndex={-1} className="font-medium outline-none" role="alert">
        {changed ? 'The list changed. Review it again.' : 'Review what will keep running'}
      </h3>
      <ul className="project-scroll">
        {review.automations.map((item) => (
          <li key={item.kind + '/' + item.id} className="grid gap-1 p-2.5">
            <span className="text-xs text-brand-main-300">
              {item.kind === 'cron' ? 'Scheduled job' : item.kind === 'webhook' ? 'Incoming webhook' : 'Linked app'}
              {' · '}{item.sandbox_id || item.id}
            </span>
            <bdi className="font-medium">{item.name}</bdi>
            {item.schedule && <code>{item.schedule}</code>}
            {item.command && <pre className="whitespace-pre-wrap text-xs leading-5">{item.command}</pre>}
          </li>
        ))}
      </ul>
      {!review.automations.length && <p>There are no remaining jobs, webhooks or linked apps to review.</p>}
    </section>
  )
}

function Suggestions({ inventory, repository, onChoose, selected, onToggle }: {
  inventory: Inventory; repository: string; onChoose: (value: string) => void
  selected: Resource[]; onToggle: (id: string) => void
}) {
  const apps = suggestedApps(inventory, repository)
  if (!inventory.suggestions.length) return null
  return (
    <>
      <label className="grid gap-1.5">
        Suggested apps
        <select className="project-field" value={repository} onChange={(event) => onChoose(event.target.value)}>
          <option value="">Start empty</option>
          {inventory.suggestions.map(({ repository }) => <option key={repository}>{repository}</option>)}
        </select>
      </label>
      {!!apps.length && (
        <div className="project-scroll">
          {apps.map((app) => (
            <label key={app.id} className="flex cursor-pointer items-center gap-2 px-2.5 py-2 hover:bg-[var(--es-hover)]">
              <input type="checkbox" checked={selected.includes(app)} onChange={() => onToggle(app.id)} />
              <span className="min-w-0 flex-1">{app.name}</span>
              <span className="text-xs text-brand-main-400">{kinds[app.kind]}</span>
            </label>
          ))}
        </div>
      )}
    </>
  )
}

type Props = { onClose: () => void } & (
  | { environment: Environment; kind: Resource['kind']; canPlace?: never; repository?: never }
  | { environment?: never; kind?: never; canPlace: boolean; repository?: string }
)

export function PlaceResources({ environment, kind, canPlace, repository: initial, onClose }: Props) {
  const navigate = useNavigate()
  const change = useProjectChange()
  const [snapshot] = useState(environment)
  const inventory = useUnplaced(!!environment || canPlace === true)
  const [name, setName] = useState(initial?.split('/').pop() ?? '')
  const [repository, setRepository] = useState(initial)
  const [excluded, setExcluded] = useState<string[]>([])
  const [resourceId, setResourceId] = useState<string>()
  const [batch, setBatch] = useState<Batch>()
  const [customName, setCustomName] = useState<string>()
  const [confirmed, setConfirmed] = useState(false)
  const { error, busy } = change
  const data = inventory.isSuccess ? inventory.data : undefined
  const repo = repository ?? (data?.suggestions.length === 1 ? data.suggestions[0].repository : '')
  const choices = data?.resources.filter((item) => item.kind === kind) ?? []
  const choice = choices.find((item) => item.id === resourceId) ?? choices[0]
  const selected = environment ? (choice ? [choice] : []) : data && canPlace
    ? suggestedApps(data, repo).filter((item) => !excluded.includes(item.id)) : []
  const current = batch?.remaining[0]
  const reload = !!batch && ['changed', 'missing', 'unknown'].includes(error?.reason ?? '')
  const close = () => {
    if (batch || error?.reason === 'unknown') change.refresh(batch?.project.slug)
    onClose()
  }

  function submit() {
    void change.run(async (signal) => {
      const project = batch?.project ?? snapshot?.project ?? await createProject(name.trim(), signal)
      if (signal.aborted) return
      let progress = batch ?? {
        project, taken: new Set(snapshot?.components.map((item) => item.slug)), added: [], remaining: selected,
      }
      if (reload) {
        const latest = await readProduction(project.slug, signal)
        if (signal.aborted) return
        if (latest.project.id !== project.id) throw new ProjectError('This project was replaced. Return to Projects.', 'missing')
        const all = [...progress.added, ...progress.remaining]
        setBatch({
          project: latest.project, taken: new Set(latest.components.map((item) => item.slug)),
          added: all.filter((item) => containsResource(latest, item)),
          remaining: progress.remaining.filter((item) => !containsResource(latest, item)),
        })
        setConfirmed(false)
        setCustomName(undefined)
        return
      }
      let fingerprint = error?.review?.fingerprint
      let label = customName
      while (progress.remaining.length) {
        const [resource, ...remaining] = progress.remaining
        setBatch(progress)
        const input = placement(resource, progress.taken, label)
        if (!validName(input.name)) throw new ProjectError('Choose a shorter resource name.', 'conflict')
        setConfirmed(!!fingerprint)
        const result = await placeResource(progress.project, input, signal, fingerprint)
        if (signal.aborted) return
        progress = {
          project: { ...progress.project, revision: result.revision }, taken: new Set(progress.taken).add(input.slug),
          added: [...progress.added, resource], remaining,
        }
        label = undefined
        fingerprint = undefined
        setCustomName(undefined)
      }
      change.refresh(project.slug)
      onClose()
      if (!environment) void navigate({ to: '/hosting/$project/production', params: { project: project.slug } })
    })
  }

  const failedCreate = !batch && error?.reason === 'unknown'
  const button = error?.review ? 'Confirm and add' : reload ? 'Reload project'
    : batch ? !current ? 'Done' : error ? 'Retry' : 'Add to production'
      : environment ? choice ? 'Add to production' : undefined : 'Create project'
  return (
    <ProjectForm title={environment ? 'Add ' + kinds[kind] : batch ? 'Project created' : 'New project'}
      description={snapshot ? 'Choose an existing resource for ' + snapshot.project.name + '.'
        : batch ? '/hosting/' + batch.project.slug + '/production' : 'Every project starts with Production.'}
      busy={busy} error={error} onClose={close} onSubmit={submit} submit={failedCreate ? undefined : button}
      disabled={batch ? customName !== undefined && !validName(customName) : !environment && !validName(name)}>
      {!batch && !environment && <ProjectName name={name} onName={(value) => { setName(value); if (!failedCreate) change.clear() }} />}
      {!batch && (canPlace || environment) && (
        inventory.isPending ? <p role="status">Looking for resources…</p> :
          !data ? <p role="alert">Couldn’t load available resources. <button type="button" className="underline"
            onClick={() => void inventory.refetch()}>Try again</button></p> :
            environment ? choice ? (
              <label className="grid gap-1.5">
                {kinds[kind]}
                <select className="project-field" value={choice.id} onChange={(event) => setResourceId(event.target.value)}>
                  {choices.map((item) => <option key={item.id} value={item.id}>{item.name} ({item.status})</option>)}
                </select>
              </label>
            ) : <p>No {kinds[kind].toLowerCase()} is available outside a project.</p> :
              <Suggestions inventory={data} repository={repo} selected={selected}
                onChoose={(next) => { setRepository(next); setExcluded([]) }}
                onToggle={(id) => setExcluded((old) => old.includes(id) ? old.filter((key) => key !== id) : [...old, id])} />
      )}
      {batch && (
        <div role="status" className="grid gap-1">
          {!!batch.added.length && <span className="flex gap-1.5"><Check aria-hidden size={16} className="shrink-0" />
            Added {batch.added.map((item) => item.name).join(', ')}.</span>}
          {current && <span>{busy ? 'Adding ' : 'Still waiting to add '}{batch.remaining.map((item) => item.name).join(', ')}.</span>}
        </div>
      )}
      {current && !error?.review && (error?.reason === 'conflict' || customName !== undefined) && (
        <ProjectName name={customName ?? current.name} onName={setCustomName} label="Name in this project" />
      )}
      {(batch ? !!current : !!selected.length) && (
        <p className="text-brand-main-200">{!batch && selected.length > 1
          ? 'This adds the selected apps to Production. Afterwards, only owners and admins can deploy to them or open a shell on them.'
          : <>This adds {current?.name ?? selected[0]?.name} to Production. Afterwards, only owners and admins can deploy to it or open a shell on it.</>}</p>
      )}
      {error?.review && <ReviewList review={error.review} changed={confirmed} />}
    </ProjectForm>
  )
}
