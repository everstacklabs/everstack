import { useLayoutEffect, useRef, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Check } from 'lucide-react'
import {
  createProject, placeResource, ProjectError, readProduction,
  type Environment, type Inventory, type Project, type Resource,
} from '@/server/hosting-projects'
import { containsResource, isDatabase, kinds, placement, suggestedApps, validName } from './project-model'
import { ProjectForm, ProjectName, ReviewList, type FormOrigin } from './project-forms'
import { useProjectChange, useUnplaced } from './use-projects'

type Batch = { project: Project; taken: Set<string>; added: Resource[]; remaining: Resource[] }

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

type Props = FormOrigin & {
  embedded?: { resource?: Resource; empty?: boolean; move?: boolean; onBusy: (busy: boolean) => void }
} & (
  | { environment: Environment; kind: Resource['kind']; canPlace?: never; repository?: never }
  | { environment?: never; kind?: never; canPlace: boolean; repository?: string }
)

export function PlaceResources({ environment, kind, canPlace, repository: initial, trigger, onClose, embedded }: Props) {
  const navigate = useNavigate()
  const change = useProjectChange()
  const [snapshot] = useState(environment)
  const preset = embedded?.resource
  const empty = embedded?.empty
  const inventory = useUnplaced(!empty && !preset && (!!environment || canPlace === true))
  const [name, setName] = useState(preset?.name ?? initial?.split('/').pop() ?? '')
  const [repository, setRepository] = useState(initial)
  const [excluded, setExcluded] = useState<string[]>([])
  const [resourceId, setResourceId] = useState<string>()
  const [batch, setBatch] = useState<Batch>()
  const [customName, setCustomName] = useState<string>()
  const [confirmed, setConfirmed] = useState(false)
  const { error, busy } = change
  const onBusy = embedded?.onBusy
  useLayoutEffect(() => { onBusy?.(busy) }, [onBusy, busy])
  useLayoutEffect(() => () => onBusy?.(false), [onBusy])
  const placementAllowed = useRef(canPlace !== false)
  useLayoutEffect(() => { placementAllowed.current = canPlace !== false }, [canPlace])
  // A refresh must not silently select another machine or add more apps
  // after the person has checked the list.
  const [data, setData] = useState<Inventory>()
  useLayoutEffect(() => {
    if (!data && inventory.isSuccess) setData(inventory.data)
  }, [data, inventory.data, inventory.isSuccess])
  const repo = repository ?? data?.suggestions[0]?.repository ?? ''
  const choices = data?.resources.filter((item) => item.kind === kind) ?? []
  const choice = preset ?? choices.find((item) => item.id === resourceId) ?? choices[0]
  const selected = empty ? [] : preset ? [preset] : environment ? (choice ? [choice] : []) : data && canPlace
    ? suggestedApps(data, repo).filter((item) => !excluded.includes(item.id)) : []
  const current = batch?.remaining[0]
  const next = batch ? current : selected[0]
  const multiple = !batch && selected.length > 1
  const reload = !!batch && ['changed', 'missing', 'unknown'].includes(error?.reason ?? '')
  // A partial batch can also end through Back, Escape or a lost role.
  // Invalidate completed writes as soon as the operation pauses.
  const refreshed = useRef<ProjectError | undefined>(undefined)
  useLayoutEffect(() => {
    if (!busy && error && refreshed.current !== error && ((!snapshot && batch) || batch?.added.length || error.reason === 'unknown')) {
      refreshed.current = error
      change.refresh(batch?.project.slug)
    }
  }, [batch, busy, error, snapshot, change.refresh])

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
        if (!placementAllowed.current) throw new ProjectError('Your access changed. Ask an owner or admin to add the remaining resources.', 'denied')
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
      if (!environment || embedded?.move) void navigate({ to: '/hosting/$project/production', params: { project: project.slug } })
    })
  }

  const failedCreate = !batch && error?.reason === 'unknown'
  const denied = error?.reason === 'denied' || (canPlace === false && (!!current || (!batch && !!initial)))
  const button = denied ? undefined : error?.review ? 'Confirm and add' : reload ? 'Reload project'
    : batch ? !current ? 'Done' : error ? 'Retry' : 'Add to production'
      : environment ? choice ? 'Add to production' : undefined : 'Create project'
  return (
    <ProjectForm embedded={!!embedded} title={environment ? kinds[kind] : batch ? 'Project created' : 'New project'}
      description={preset && snapshot ? 'Add ' + preset.name + ' to ' + snapshot.project.name + '.'
        : snapshot ? 'Choose an existing resource for ' + snapshot.project.name + '.'
        : batch ? '/hosting/' + batch.project.slug + '/production' : 'Every project starts with Production.'}
      busy={busy} error={error} trigger={trigger} onClose={onClose} onSubmit={submit} submit={failedCreate ? undefined : button}
      machineId={next && !isDatabase(next) ? next.id : undefined}
      disabled={batch ? customName !== undefined && !validName(customName)
        : !environment && (!validName(name) || (!empty && !preset && canPlace && (inventory.isPending || (!!initial && !data))))}>
      {!batch && !environment && <ProjectName name={name} onName={(value) => { setName(value); if (!failedCreate) change.clear() }} />}
      {!batch && preset && <p className="break-all">{kinds[preset.kind]} · {preset.name} · {preset.id}</p>}
      {!batch && !empty && !preset && (canPlace || environment) && (
        inventory.isPending ? <p role="status">Looking for resources…</p> :
          !data ? <p role="alert">Couldn’t load available resources. <button type="button" className="underline"
            onClick={() => void inventory.refetch()}>Try again</button></p> :
            environment ? choice ? (
              <label className="grid gap-1.5">
                <span>{kinds[kind]}</span>
                <select autoFocus className="project-field" value={choice.id} onChange={(event) => setResourceId(event.target.value)}>
                  {choices.map((item) => <option key={item.id} value={item.id}>{item.name} ({item.status})</option>)}
                </select>
              </label>
            ) : <p>No {kinds[kind].toLowerCase()} is available outside a project.</p> :
              <Suggestions inventory={data} repository={repo} selected={selected}
                onChoose={(next) => { setRepository(next); setExcluded([]) }}
                onToggle={(id) => setExcluded((old) => old.includes(id) ? old.filter((key) => key !== id) : [...old, id])} />
      )}
      {batch && (!environment || !current) && (
        <div role="status" className="grid gap-1">
          {!!batch.added.length && <span className="flex gap-1.5"><Check aria-hidden size={16} className="shrink-0" />
            Added {batch.added.map((item) => item.name).join(', ')}.</span>}
          {current && <span>{busy ? 'Adding ' : 'Still waiting to add '}{batch.remaining.map((item) => item.name).join(', ')}.</span>}
        </div>
      )}
      {current && !error?.review && (error?.reason === 'conflict' || customName !== undefined) && (
        <ProjectName name={customName ?? current.name} onName={setCustomName} label="Name in this project" />
      )}
      {denied && error?.reason !== 'denied' && <p role="alert">Your access changed. Ask an owner or admin to add the remaining resources.</p>}
      {next && !denied && (
        <p className="text-brand-main-200">
          This adds {multiple ? 'the selected apps' : next.name} to Production.{' '}
          {isDatabase(next) ? 'Only owners and admins can manage a Production database.' :
            next.kind === 'sandbox' ? 'Shell access stays the same until an app is deployed.' : <>
              Afterwards, only owners and admins can deploy to {multiple ? 'them' : 'it'} or open a shell on {multiple ? 'them' : 'it'}.
              Anyone with prior shell access could have left a way back in, and recreating
              {multiple ? ' these machines' : ' the machine'} gives you a clean start.
            </>}
        </p>
      )}
      {!denied && error?.review && <ReviewList review={error.review} changed={confirmed} />}
    </ProjectForm>
  )
}
