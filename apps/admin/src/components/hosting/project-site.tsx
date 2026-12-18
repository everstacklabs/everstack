import { useRef, useState, type RefObject } from 'react'
import { Link, useNavigate } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { ArrowUpRight, Globe, Lock } from 'lucide-react'
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@everstack/ui/components'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { publicAddress } from '@/lib/hosting-address'
import { productAccess } from '@/server/hosting-policy'
import type { PlacedSite, SiteComponent } from '@/server/hosting-products'
import { readProduction, ProjectError, type Project } from '@/server/hosting-projects'
import { changeSite, checkSiteChange, type SiteChange } from '@/server/hosting-site-placements'
import { bucketSize, fileCount } from './bucket-format'
import { Address, DetailTabs, StateDot } from './detail-parts'
import { nativeSite, siteTarget } from './hosting-search'
import { ProjectForm, ProjectName } from './project-forms'
import { componentSlug, siteStatus, validName } from './project-model'
import { usePublishDetail, emptyHosting, type serviceProject } from './project-navigation'
import { ReadOnlyBar, ServiceFrame } from './service-frame'
import { ServiceSettings } from './service-settings'
import { acknowledgment } from './start-site'
import { nextStep, useSiteChange, type SiteStep } from './use-site-change'
import { useProjects } from './use-projects'
import './app-output.css'

type Service = ReturnType<typeof serviceProject>
type Access = ReturnType<typeof productAccess>

const published = (value?: string) => value ? new Intl.DateTimeFormat('en-GB', {
  day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit', timeZone: 'UTC', timeZoneName: 'short',
}).format(new Date(value)) : 'Never'

export function ProjectSite({ project, item, settings }: { project: Service; item: SiteComponent; settings: boolean }) {
  const { service } = project
  const access = productAccess(service.caps)
  const palette = usePublishDetail({ ...emptyHosting, active: 'overview', crumbMark: <Globe aria-hidden size={16} /> }, project)
  const status = siteStatus(item.product)
  const host = publicAddress(item.product?.url)?.host
  const source = service.environment.project
  const open = item.placement === 'placed' && <Link {...nativeSite(item.product.slug)} className="hosting-control">
    Open in Sites<ArrowUpRight size={14} aria-hidden />
  </Link>
  return <>
    <ServiceFrame service={service} mark={<Globe aria-hidden size={24} />} action={open}
      status={<StateDot label={status} positive={status === 'Published'} waiting={status === 'Unpublished'}
        negative={item.placement === 'missing'} />}
      address={host ? <Address host={host} /> : <span className="hd-address"><Lock size={13} aria-hidden />No public address</span>}>
      <DetailTabs active={settings ? 'settings' : 'overview'}>
        <Link {...siteTarget(source.slug, item.id)} aria-current={!settings ? 'page' : undefined}
          data-tab-on={!settings ? '' : undefined}>Overview</Link>
        <Link {...siteTarget(source.slug, item.id, 'settings')} aria-current={settings ? 'page' : undefined}
          data-tab-on={settings ? '' : undefined}>Settings</Link>
      </DetailTabs>
      {!service.caps.production ? <ReadOnlyBar /> : !access.canPlaceSites &&
        <div className="service-bar" role="note"><Lock size={14} aria-hidden />
          You need Sites write access to move or remove this website.</div>}
      {settings ? <SiteSettings item={item} source={source} access={access} /> : <SiteOverview item={item} />}
    </ServiceFrame>
    {palette}
  </>
}

function SiteOverview({ item }: { item: SiteComponent }) {
  if (item.placement === 'missing') return <div className="hd-empty" role="status">
    <p className="font-medium text-brand-main-50">This website was deleted or replaced.</p>
    <p>Remove it from the project in Settings. A new website with the same name is not linked here.</p>
  </div>
  const { product } = item
  return <>
    <dl className="hd-readings">
      <div><dt>Version</dt><dd>{product.current_version ? 'v' + product.current_version : 'None'}</dd></div>
      <div><dt>Files</dt><dd>{product.file_count.toLocaleString('en-GB')}</dd></div>
      <div><dt>Size</dt><dd>{bucketSize(product.total_bytes)}</dd></div>
    </dl>
    <div className="service-settings">
      <section className="hd-section">
        <h2>Website</h2>
        {[
          ['Status', product.status === 'disabled' ? 'Disabled. Visitors can’t open it.' : product.current_version
            ? 'Published' : 'Not published yet. Publish a version in Sites.'],
          ['Last published', published(product.last_published_at)],
          ['Contents', fileCount(product.file_count) + ' · ' + bucketSize(product.total_bytes)],
        ].map(([label, value]) => <div key={label} className="hd-setting">
          <div className="min-w-0 flex-1 text-sm font-medium text-brand-main-50">{label}</div>
          <div className="hd-meta min-w-0">{value}</div>
        </div>)}
        <div className="hd-setting">
          <div className="min-w-0 flex-1 text-sm font-medium text-brand-main-50">Versions and files</div>
          <div className="flex flex-wrap gap-3">
            <Link className="hd-link" {...nativeSite(product.slug, 'versions')}>Versions</Link>
            <Link className="hd-link" {...nativeSite(product.slug, 'settings')}>Site settings</Link>
          </div>
        </div>
      </section>
    </div>
  </>
}

function SiteSettings({ item, source, access }: { item: SiteComponent; source: Project; access: Access }) {
  const [dialog, setDialog] = useState<'move' | 'detach'>()
  const [picked, setPicked] = useState<string>()
  const moveButton = useRef<HTMLButtonElement>(null)
  const removeButton = useRef<HTMLButtonElement>(null)
  const placed = item.placement === 'placed'
  const projects = useProjects(access.canPlaceSites && placed)
  const others = projects.data?.filter((row) => row.id !== source.id) ?? []
  const rule = !access.canPlaceSites ? 'Requires an owner or admin with Sites write access.' : undefined
  const destination = others.find((row) => row.id === picked)
  const placeholder = !access.canPlaceSites ? 'Choose a project' : projects.isPending ? 'Loading projects…'
    : projects.isError ? 'Couldn’t load projects' : others.length ? 'Choose a project' : 'No other projects'
  return <>
    <ServiceSettings sections={[
      { title: 'Updates', rows: [
        { label: 'Who can change it', detail: 'Updates made with API keys or by agents are refused. Only owners and admins can change it.' },
        ...(placed ? [{ label: 'Publishing and domains', detail: 'Publish versions and manage the address in Sites.',
          field: <Link className="hosting-control" {...nativeSite(item.product.slug, 'settings')}>Site settings</Link> }] : []),
      ] },
      ...(placed ? [{ title: 'Project', rows: [
        { label: 'Move to another project', rule,
          detail: 'It keeps its address and versions. Owners and admins of the other project can change it afterwards.',
          field: <div className="flex flex-wrap gap-2">
            <Select value={picked ?? ''} disabled={!access.canPlaceSites || !others.length} onValueChange={setPicked}>
              <SelectTrigger aria-label="Destination project" className="project-field min-w-[180px]">
                <SelectValue placeholder={placeholder} />
              </SelectTrigger>
              <SelectContent align="end" className="project-menu">
                {others.map((row) => <SelectItem key={row.id} value={row.id}>{row.name}</SelectItem>)}
              </SelectContent>
            </Select>
            <button ref={moveButton} type="button" className="hosting-control"
              disabled={!access.canPlaceSites || !destination} onClick={() => setDialog('move')}>Move</button>
          </div> },
      ] }] : []),
      { title: 'Remove ' + item.name, rows: [
        { label: 'Remove from project', rule,
          detail: placed ? 'Only removes the website from this project. It stays published at its address.'
            : 'Removes the leftover entry from this project.',
          field: <button ref={removeButton} type="button" className="hosting-control"
            disabled={!access.canPlaceSites} onClick={() => setDialog('detach')}>Remove</button> },
      ] },
    ]} />
    {dialog === 'move' && destination && placed && access.canPlaceSites &&
      <MoveSite item={item} source={source} destination={destination} access={access} trigger={moveButton}
        onClose={() => setDialog(undefined)} />}
    {dialog === 'detach' && access.canPlaceSites &&
      <DetachSite item={item} source={source} access={access} trigger={removeButton} onClose={() => setDialog(undefined)} />}
  </>
}

type Dialog = { source: Project; access: Access; trigger: RefObject<HTMLButtonElement | null>; onClose: () => void }
type MoveIntent = { request_id: string; name: string; slug: string; destination: Project }

function buttonFor(step: SiteStep, busy: boolean, action: string) {
  return busy ? undefined : step === 'stop' ? 'Close' : step === 'reload' ? 'Reload'
    : step === 'check' ? 'Check projects' : step === 'retry' ? 'Retry same request' : action
}

function MoveSite({ item, source, destination: chosen, access, trigger, onClose }: Dialog & {
  item: PlacedSite; destination: Project
}) {
  const navigate = useNavigate()
  const key = useHostingKey()
  const { run, busy, error, clear } = useSiteChange()
  const [name, setName] = useState(item.name)
  const [round, setRound] = useState(0)
  const [intent, setIntent] = useState<MoveIntent>()
  const [step, setStep] = useState<SiteStep>('edit')
  // Read both maps once per review. A changed source or destination needs
  // a new review, never a silent swap under a saved request.
  const review = useQuery({
    queryKey: ['hosting-site-move', ...key, source.id, chosen.id, item.id, item.placement_id, access.mode, round],
    retry: false, gcTime: 0, staleTime: Infinity, refetchOnWindowFocus: false,
    queryFn: async ({ signal }) => {
      const [from, to] = await Promise.all([readProduction(source.slug, signal, access), readProduction(chosen.slug, signal, access)])
      const current = from.components.find((row) => row.id === item.id)
      if (from.project.id !== source.id || to.project.id !== chosen.id || from.truncated || to.truncated ||
        current?.kind !== 'site' || current.placement_id !== item.placement_id) {
        throw new ProjectError('The project or website changed. Close and review it again.', 'changed')
      }
      return { source: from.project, destination: to.project, taken: new Set(to.components.map((row) => row.slug)) }
    },
  })
  const snapshot = review.data
  const change = (input: MoveIntent, from: Project): SiteChange => ({ action: 'move', ...input, source: from, item })
  function done(component?: string) {
    return () => {
      onClose()
      void navigate(component ? { ...siteTarget(chosen.slug, component), replace: true } : {
        to: '/hosting/$project/production', params: { project: chosen.slug }, replace: true,
      })
    }
  }
  function submit() {
    if (step === 'stop') return onClose()
    if (step === 'reload') {
      setIntent(undefined)
      setStep('edit')
      clear()
      setRound((value) => value + 1)
      return
    }
    if (!snapshot) return
    if (step === 'check' && intent) {
      return void run(async (signal) => {
        try {
          const result = await checkSiteChange(change(intent, snapshot.source), access, signal)
          if (signal.aborted) return
          if (result.done) return done(result.component)
          setStep('retry')
        } catch (failure) {
          if (!signal.aborted) setStep(nextStep(failure))
          throw failure
        }
      })
    }
    // A retry sends the saved request again: same ID, names and revisions.
    const input = intent ?? { request_id: crypto.randomUUID(), name: name.trim(),
      slug: componentSlug('site', name, snapshot.taken), destination: snapshot.destination }
    setIntent(input)
    void run(async (signal) => {
      try {
        const component = await changeSite(change(input, snapshot.source), signal)
        if (signal.aborted) return
        return done(component)
      } catch (failure) {
        if (!signal.aborted) {
          const next = nextStep(failure)
          setStep(next)
          if (next === 'edit') setIntent(undefined)
        }
        throw failure
      }
    }, [source.slug, chosen.slug])
  }
  const failed = review.isError && step === 'edit'
  return <ProjectForm title="Move website" trigger={trigger} busy={busy} error={error} onClose={onClose}
    onSubmit={failed ? () => setRound((value) => value + 1) : submit}
    description={'Move ' + item.name + ' from ' + source.name + ' to ' + chosen.name + '. It keeps its address and versions.'}
    submit={failed ? 'Reload' : snapshot || step !== 'edit' ? buttonFor(step, busy, 'Move website') : undefined}
    disabled={review.isFetching || (step === 'edit' && !failed && (!snapshot || !validName(name)))}>
    {review.isPending && <p role="status">Checking both projects…</p>}
    {failed && <p role="alert">{review.error instanceof ProjectError ? review.error.message : 'Couldn’t check both projects.'}</p>}
    {snapshot && <fieldset disabled={!!intent} className="grid gap-3" onChange={() => { if (step === 'edit') clear() }}>
      <ProjectName label={'Name in ' + chosen.name} name={name} onName={setName} />
    </fieldset>}
    <p className="text-brand-main-200">{acknowledgment}</p>
    {step === 'retry' && !busy && <p role="status">The website didn’t move. You can send the same request again.</p>}
  </ProjectForm>
}

function DetachSite({ item, source: current, access, trigger, onClose }: Dialog & { item: SiteComponent }) {
  const navigate = useNavigate()
  const { run, busy, error, refresh } = useSiteChange()
  const [step, setStep] = useState<SiteStep>('edit')
  // Keep the revision shown when the dialog opened, so a retry is identical.
  const [source] = useState(current)
  const change: SiteChange = { action: 'detach', source, item }
  const back = () => () => {
    onClose()
    void navigate({ to: '/hosting/$project/production', params: { project: source.slug }, replace: true })
  }
  function submit() {
    if (step === 'stop') return onClose()
    if (step === 'reload') {
      refresh([source.slug])
      return onClose()
    }
    if (step === 'check') {
      return void run(async (signal) => {
        try {
          const result = await checkSiteChange(change, access, signal)
          if (signal.aborted) return
          if (result.done) return back()
          setStep('retry')
        } catch (failure) {
          if (!signal.aborted) setStep(nextStep(failure))
          throw failure
        }
      })
    }
    void run(async (signal) => {
      try {
        await changeSite(change, signal)
        if (signal.aborted) return
        return back()
      } catch (failure) {
        if (!signal.aborted) setStep(nextStep(failure))
        throw failure
      }
    }, [source.slug])
  }
  return <ProjectForm title="Remove website" trigger={trigger} busy={busy} error={error} onClose={onClose} onSubmit={submit}
    danger={step === 'edit'} submit={buttonFor(step, busy, 'Remove from project')}
    description={item.placement === 'missing' ? 'This removes the leftover entry from ' + source.name + '.'
      : 'This removes ' + item.name + ' from ' + source.name + '. It stays published at its address.'}>
    {step === 'retry' && !busy && <p role="status">The website is still in the project. You can send the same request again.</p>}
  </ProjectForm>
}
