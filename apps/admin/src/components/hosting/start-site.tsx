import { useLayoutEffect, useState } from 'react'
import { useNavigate } from '@tanstack/react-router'
import { Globe, ShieldCheck } from 'lucide-react'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { publicAddress } from '@/lib/hosting-address'
import { productAccess } from '@/server/hosting-policy'
import type { UnplacedSite } from '@/server/hosting-products'
import { createProject, ProjectError, readProduction, type Environment, type Project } from '@/server/hosting-projects'
import { changeSite, checkSiteChange, type SiteChange } from '@/server/hosting-site-placements'
import { ProjectName } from './project-forms'
import { componentSlug, validName } from './project-model'
import { siteDetail } from './site-choices'
import type { StartContext, StartPages } from './start-registry'
import { nextStep, useSiteChange, type SiteStep } from './use-site-change'
import { useProjects } from './use-projects'

export const acknowledgment = 'After this, updates made with API keys or by agents will be refused. Only owners and admins can change it.'

type Target = { project: Project; taken: Set<string> }
type Intent = { request_id: string; name: string; slug: string; destination: Project }

const target = (environment: Environment): Target => ({
  project: environment.project, taken: new Set(environment.components.map((item) => item.slug)),
})

export function placeChange(intent: Intent, site: UnplacedSite): SiteChange {
  return { action: 'place', ...intent, site, automation_acknowledged: true }
}

// Read the expanded map so website and bucket slugs count as taken.
async function verified(project: Project, access: ReturnType<typeof productAccess>, signal: AbortSignal) {
  const latest = await readProduction(project.slug, signal, access)
  if (latest.truncated || latest.project.id !== project.id || latest.id !== project.production_id) {
    throw new ProjectError('Couldn’t verify this project. Choose another project.', 'missing')
  }
  return target(latest)
}

export function StartSite({ environment, page, context, onBusy, onClose }: {
  environment?: Environment; page: { kind: 'site' } & StartPages['site']; context: StartContext
  onBusy: (value: boolean) => void; onClose: () => void
}) {
  const navigate = useNavigate()
  const key = useHostingKey()
  const access = productAccess(context.caps)
  const { site, move } = page
  const choosing = !environment && !!move
  const projects = useProjects(choosing)
  const { run, busy, error, clear } = useSiteChange()
  const [name, setName] = useState(site.name)
  const [projectName, setProjectName] = useState(site.name)
  const [picked, setPicked] = useState<string>()
  const [destination, setDestination] = useState(() => environment && target(environment))
  const [agreed, setAgreed] = useState(false)
  const [intent, setIntent] = useState<Intent>()
  const [step, setStep] = useState<SiteStep>('edit')
  const [created, setCreated] = useState(false)
  const project = destination?.project
  useLayoutEffect(() => {
    onBusy(busy)
    return () => onBusy(false)
  }, [busy, onBusy])

  function reset(next?: Target) {
    // A different destination or a reloaded revision needs a fresh review.
    setDestination(next)
    setIntent(undefined)
    setAgreed(false)
    setStep('edit')
    clear()
  }

  function choose(id: string) {
    const chosen = projects.data?.find((item) => item.id === id)
    setPicked(id)
    reset()
    if (!chosen) return
    void run(async (signal) => {
      const next = await verified(chosen, access, signal)
      if (!signal.aborted) setDestination(next)
    })
  }

  function finish(component: string | undefined, slug: string, id: string) {
    return () => {
      onClose()
      void navigate({
        to: '/hosting/$project/production', params: { project: slug },
        state: component ? { hostingReturn: { project: id, scope: JSON.stringify(key), resource: 'site/' + component } } : undefined,
      })
    }
  }

  const problem = environment?.truncated ? 'Reload the full project before adding a website.'
    : choosing && !project ? 'Choose a destination project.'
    : !validName(name) || (!project && !validName(projectName)) ? 'Enter a valid name.'
    : !agreed ? 'Confirm who can change this website.' : ''
  const disabled = busy || ((step === 'edit' || step === 'retry') && !!problem)

  function submit() {
    if (disabled) return
    if (step === 'stop') {
      onClose()
      void navigate(project ? { to: '/hosting/$project/production', params: { project: project.slug } } : { to: '/hosting' })
      return
    }
    if (step === 'reload' && project) {
      void run(async (signal) => {
        const next = await verified(project, access, signal)
        if (!signal.aborted) reset(next)
      })
      return
    }
    if (step === 'check' && intent) {
      void run(async (signal) => {
        try {
          const result = await checkSiteChange(placeChange(intent, site), access, signal)
          if (signal.aborted) return
          if (result.done) return finish(result.component, intent.destination.slug, intent.destination.id)
          setStep('retry')
        } catch (failure) {
          if (!signal.aborted) setStep(nextStep(failure))
          throw failure
        }
      })
      return
    }
    void run(async (signal) => {
      let current = destination
      if (!current) {
        // Project creation has no receipt. Never repeat a possibly successful POST.
        try {
          const made = await createProject(projectName.trim(), signal)
          if (signal.aborted) return
          current = { project: made, taken: new Set() }
          setDestination(current)
          setCreated(true)
        } catch (failure) {
          if (!signal.aborted && (!(failure instanceof ProjectError) || failure.reason === 'unknown')) {
            setStep('stop')
            throw new ProjectError('Couldn’t confirm project creation. Reopen the project from Projects before trying again.')
          }
          throw failure
        }
      }
      // A retry sends the exact request again: same ID, name and revision.
      const input = intent ?? {
        request_id: crypto.randomUUID(), name: name.trim(), slug: componentSlug('site', name, current.taken),
        destination: current.project,
      }
      setIntent(input)
      try {
        const component = await changeSite(placeChange(input, site), signal)
        if (signal.aborted) return
        return finish(component, input.destination.slug, input.destination.id)
      } catch (failure) {
        if (!signal.aborted) {
          const next = nextStep(failure)
          setStep(next)
          if (next === 'edit') setIntent(undefined)
        }
        throw failure
      }
    }, [destination?.project.slug ?? intent?.destination.slug])
  }

  const locked = busy || !!intent || step === 'stop'
  const host = publicAddress(site.product.url)?.host
  const button = busy ? 'Working…' : step === 'stop' ? project ? 'Check project' : 'Check Projects'
    : step === 'reload' ? 'Reload project' : step === 'check' ? 'Check project'
    : step === 'retry' ? 'Retry same request' : !project && !choosing ? 'Create project and add' : 'Add to project'
  return (
    <form className="start-config" onSubmit={(event) => { event.preventDefault(); submit() }}>
      <fieldset className="start-fields" disabled={locked} onChange={() => { if (step === 'edit') clear() }}>
        <section className="start-section">
          <h3><Globe size={16} aria-hidden />Website</h3>
          <div className="start-source">
            <Globe size={18} aria-hidden className="shrink-0" />
            <span className="grid min-w-0 flex-1">
              <bdi className="truncate font-medium text-brand-main-50">{site.name}</bdi>
              <span className="start-meta truncate">{siteDetail(site)}</span>
            </span>
          </div>
          <p className="start-meta mt-2">{host ? 'It keeps its address, ' + host + ', and its versions.'
            : 'It keeps its versions. Nothing is copied or published again.'}</p>
        </section>
        <section className="start-section">
          <h3>Project</h3>
          <div className="start-grid">
            {choosing && <div className="start-label">
              <span>Destination project</span>
              <Select value={picked ?? ''} disabled={locked || created || projects.isPending} onValueChange={choose}>
                <SelectTrigger aria-label="Destination project" className="project-field">
                  <SelectValue placeholder={projects.isPending ? 'Loading projects…' : 'Choose a project'} />
                </SelectTrigger>
                <SelectContent align="start" className="project-menu">
                  {projects.data?.map((item) => <SelectItem key={item.id} value={item.id}>{item.name}</SelectItem>)}
                </SelectContent>
              </Select>
              {projects.isError && <span role="alert" className="text-danger">Couldn’t load projects.</span>}
            </div>}
            {!environment && !choosing && !created && <ProjectName name={projectName} onName={setProjectName} />}
            <ProjectName label="Name in this project" name={name} onName={setName} />
          </div>
        </section>
        <section className="start-section">
          <h3><ShieldCheck size={14} aria-hidden />Who can change it</h3>
          <label className="start-toggle items-start">
            <input type="checkbox" className="mt-0.5" checked={agreed} onChange={(event) => setAgreed(event.target.checked)} />
            <span>{acknowledgment}</span>
          </label>
        </section>
      </fieldset>
      <div className="start-summary">
        <fieldset className="min-w-0">
          <h3>What gets added</h3>
          <div className="start-summary-line">
            <Globe size={18} aria-hidden />
            <span className="min-w-0 flex-1">
              <span className="truncate">{name.trim() || site.name}</span>
              <span className="start-meta">Website · {siteDetail(site)}</span>
            </span>
          </div>
        </fieldset>
        <p className="start-meta wrap-anywhere">{project ? 'Adding to ' + project.name : choosing ? 'No project chosen'
          : 'New project' + (projectName.trim() ? ' · ' + projectName.trim() : '')} · Production</p>
        <div className="start-confirm">
          {created && project && <span>Project created · {project.name}</span>}
          {error ? <p role="alert" className="text-danger">{error.message}</p> :
            step === 'retry' && !busy && <p role="status">The website wasn’t added. You can send the same request again.</p>}
          <button className="hosting-control start-primary" disabled={disabled}>{button}</button>
          {!error && step === 'edit' && <span className="start-meta">{problem || 'Only owners and admins can change Production.'}</span>}
        </div>
      </div>
    </form>
  )
}
