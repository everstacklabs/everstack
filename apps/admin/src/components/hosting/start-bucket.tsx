import { useLayoutEffect, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { FolderOpen, Lock } from 'lucide-react'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { BucketError, createBucket, type BucketCreate } from '@/server/hosting-buckets'
import { productAccess } from '@/server/hosting-policy'
import { createProject, ProjectError, readProduction, type Environment, type Project } from '@/server/hosting-projects'
import { BucketEstimate, useHostingPrices } from './hosting-prices'
import { ProjectName } from './project-forms'
import { componentSlug, validName } from './project-model'
import { useBucketChange } from './use-bucket-change'
import type { StartContext } from './start-registry'

type Destination = { project: Project; taken: Set<string> }
const destination = (environment: Environment): Destination => ({
  project: environment.project, taken: new Set(environment.components.map((item) => item.slug)),
})

export function BucketChoicePrice() {
  const book = useHostingPrices()
  return <BucketEstimate book={book} rateOnly />
}

export function StartBucket({ environment, onBusy, onClose, context }: {
  environment?: Environment; onBusy: (value: boolean) => void; onClose: () => void; context: StartContext
}) {
  const navigate = useNavigate()
  const key = useHostingKey()
  const book = useHostingPrices()
  const { run, write, busy, error, clear } = useBucketChange()
  const [name, setName] = useState('uploads')
  const [projectName, setProjectName] = useState('')
  const [target, setTarget] = useState(() => environment && destination(environment))
  const [intent, setIntent] = useState<BucketCreate>()
  const [review, setReview] = useState(false)
  const [checkProjects, setCheckProjects] = useState(false)
  const [reloaded, setReloaded] = useState(false)
  const project = target?.project
  const stop = checkProjects || error?.reason === 'missing' || error?.reason === 'denied' ||
    (error instanceof BucketError && error.code === 'request_used')
  const problem = environment?.truncated ? 'Reload the full project before adding file storage.'
    : !validName(name) || (!project && !validName(projectName)) ? 'Enter a valid bucket and project name.' : ''
  const disabled = busy || (!stop && !review && !!problem)
  useLayoutEffect(() => {
    onBusy(busy)
    return () => onBusy(false)
  }, [busy, onBusy])

  function submit() {
    if (disabled) return
    if (stop) {
      onClose()
      void navigate(project ? { to: '/hosting/$project/production', params: { project: project.slug } } : { to: '/hosting' })
      return
    }
    if (review && project) {
      void run(async (signal) => {
        const latest = await readProduction(project.slug, signal, productAccess(context.caps))
        if (signal.aborted) return
        if (latest.truncated || latest.project.id !== project.id || latest.id !== project.production_id) {
          throw new ProjectError('Couldn’t verify this project. Check the project list.', 'missing')
        }
        setTarget(destination(latest))
        setIntent(undefined)
        setReview(false)
        setReloaded(true)
      })
      return
    }
    void write(project?.slug, async (signal) => {
      let current = target
      try {
        if (!current) {
          // Project creation has no receipt. Never repeat a possibly successful
          // POST, even if the next call times out or the user edits the name.
          try {
            const created = await createProject(projectName.trim(), signal)
            if (signal.aborted) return
            current = { project: created, taken: new Set() }
            setTarget(current)
          } catch (failure) {
            if (!signal.aborted && (!(failure instanceof ProjectError) || failure.reason === 'unknown')) {
              setCheckProjects(true)
              throw new ProjectError('Couldn’t confirm project creation. Reopen the project from Projects before trying again.')
            }
            throw failure
          }
        }
        const input = intent ?? {
          request_id: crypto.randomUUID(), name: name.trim(), slug: componentSlug('bucket', name, current.taken),
        }
        setIntent(input)
        const selectedProject = current.project
        const created = await createBucket(selectedProject, input, signal)
        if (signal.aborted) return
        return () => {
          onClose()
          void navigate({
            to: '/hosting/$project/production', params: { project: selectedProject.slug },
            state: { hostingReturn: { project: selectedProject.id, scope: JSON.stringify(key), resource: 'bucket/' + created.component_id } },
          })
        }
      } catch (failure) {
        if (!signal.aborted && failure instanceof BucketError) {
          if (failure.code === 'changed' || failure.code === 'conflict') setReview(true)
          if (failure.code === 'invalid') setIntent(undefined)
        }
        throw failure
      }
    })
  }

  return (
    <form className="start-config" onSubmit={(event) => { event.preventDefault(); submit() }}>
      <fieldset className="start-fields" disabled={busy || !!intent || stop} onChange={clear}>
        <section className="start-section">
          <h3><FolderOpen size={16} aria-hidden />File storage</h3>
          <div className="start-grid">
            <ProjectName label="Bucket name" name={name} onName={setName} />
            {!environment && !project && <ProjectName name={projectName} onName={setProjectName} />}
          </div>
        </section>
        <section className="start-section">
          <h3><Lock size={14} aria-hidden />Private access</h3>
          <p>Only people with storage access to this project can read files. There are no public links.</p>
        </section>
        <section className="start-section">
          <h3>Storage limits</h3>
          <p>Up to 16 MiB per file and 5,000 files per bucket. Project buckets share 1 GiB and 10,000 files per instance.</p>
          <p className="start-meta mt-1">Your plan may have a lower limit.</p>
        </section>
      </fieldset>
      <div className="start-summary">
        <fieldset className="min-w-0">
          <h3>What gets created</h3>
          <div className="start-summary-line">
            <FolderOpen size={18} aria-hidden />
            <span className="min-w-0 flex-1">
              <span className="truncate">{name.trim() || 'File storage'}</span>
              <span className="start-meta">Private bucket · 0 files · 0 B</span>
            </span>
          </div>
          <div className="mt-2"><BucketEstimate book={book} bytes={0} /></div>
        </fieldset>
        <p className="start-meta wrap-anywhere">{project ? 'Adding to ' + project.name : 'New project' +
          (projectName.trim() ? ' · ' + projectName.trim() : '')} · Production</p>
        <div className="start-confirm">
          {!environment && project && <span>Project created · {project.name}</span>}
          {error ? <p role="alert" className="text-danger">{error.message}</p> :
            reloaded && !busy && <p role="status">Project refreshed. Review the name before creating the bucket.</p>}
          <button className="hosting-control start-primary" disabled={disabled}>
            {busy ? 'Working…' : stop ? project ? 'Check project' : 'Check Projects' :
              review ? 'Reload project' : intent ? 'Retry same request' : 'Create bucket'}
          </button>
          {!error && <span className="start-meta">{problem || 'Only owners and admins can change Production.'}</span>}
        </div>
      </div>
    </form>
  )
}
