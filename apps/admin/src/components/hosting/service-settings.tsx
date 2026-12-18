import { useRef, useState, type ReactNode } from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ShieldCheck } from 'lucide-react'
import { canRedeploy, releaseKind } from '@/components/deployments/sandbox/deployments/release-model'
import { SavedSize } from '@/components/deployments/sandbox/saved-size'
import { sandboxSpec, specWords } from '@/components/deployments/sandbox/sandbox-model'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { replayBlock } from '@/lib/replay-privacy'
import { readSandboxMachines, type SandboxInstance } from '@/server/sandbox'
import type { AppDetail } from './app-detail'
import { BrandMark } from './brand-mark'
import { Setting } from './detail-parts'
import { HostingEstimate, machineItem, useHostingPrices, type HostingPriceBook } from './hosting-prices'
import { EditProject } from './project-forms'
import type { ProjectService } from './project-navigation'
import { usePushDeployRow, webOnlyPush } from './push-deploy'
import { excerpt, releaseSource } from './release-summary'
import { ownerOnly } from './service-frame'

export type Row = { label: string; detail?: string; notice?: ReactNode; rule?: string; field?: ReactNode; soon?: boolean }
type Section = { title: string; rows: Row[]; footer?: ReactNode }

export const webOnlySource: Section = { title: 'Source', rows: [webOnlyPush] }

export function ServiceSettings({ sections }: { sections: Section[] }) {
  const [query, setQuery] = useState('')
  const term = query.toLowerCase().trim()
  const visible = sections.map((section) => ({
    ...section,
    rows: section.rows.filter((row) =>
      [section.title, row.label, row.detail, row.rule].some((text) => text?.toLowerCase().includes(term))),
  })).filter((section) => section.rows.length)
  return (
    <div className="service-settings" {...replayBlock}>
      <input type="search" className="project-field" aria-label="Filter settings" placeholder="Filter settings"
        autoComplete="off" value={query} onChange={(event) => setQuery(event.target.value)} />
      {visible.map(({ title, rows, footer }) => (
        <section key={title} className="hd-section">
          <h2>{title}</h2>
          {rows.map(({ label, field, detail, notice, rule, soon }) => (
            <Setting key={label} label={label} detail={(detail || notice || rule) && <>
              {detail}{notice}
              {rule && <span className="service-rule"><ShieldCheck size={13} aria-hidden />{rule}</span>}
            </>}>
              {soon ? <button type="button" className="hosting-control" {...replayBlock} aria-label={label + ', Coming soon'} disabled>Coming soon</button> : field}
            </Setting>
          ))}
          {footer}
        </section>
      ))}
      {!visible.length && <p className="hd-empty" role="status">Nothing matches. Try another setting.</p>}
    </div>
  )
}

function Resize({ machine, book }: { machine: SandboxInstance; book: HostingPriceBook | null }) {
  const key = useHostingKey()
  const sizes = useQuery({
    queryKey: ['hosting-sizes', ...key], queryFn: ({ signal }) => readSandboxMachines(signal),
    gcTime: 0, retry: false,
  })
  if (sizes.isError) return <button type="button" className="hd-link" onClick={() => void sizes.refetch()}>Retry loading sizes</button>
  if (!sizes.isSuccess) return <span className="hd-meta" role="status">Loading sizes…</span>
  return <SavedSize instance={machine} sizes={sizes.data.sizes} showPrices={false}
    renderEstimate={(next) => <HostingEstimate book={book} title="Proposed size, per copy"
      items={[machineItem(machine.id, sizes.data.machineClass, next)]} />}
    unavailable={<span className="hd-meta">No other sizes fit this disk.</span>} />
}

// A release pool lists IDs, not verified replica shapes. Show a rate for
// this machine only, never multiply it by a readiness or replica limit.
export function CurrentSizeEstimate({ machine, book }: { machine: SandboxInstance; book: HostingPriceBook | null }) {
  if (!book) return null
  const machineClass = machine.config?.machine_class ?? machine.config?.machineClass
  return <div className="pt-2">
    <HostingEstimate book={book} title="New run at this size, per copy"
      items={[machineItem(machine.id, machineClass, sandboxSpec(machine))]} />
    <p className="hd-meta">Running machines keep the rate they started with.</p>
  </div>
}

export function sizeRow(machine: SandboxInstance, edit: boolean, book: HostingPriceBook | null): Row {
  const saved = machine.resizeRevision && machine.continuity?.saveState === 'verified' && !machine.billingStartedAt
  return {
    label: 'Size', detail: specWords(sandboxSpec(machine), true) || 'No size reported',
    rule: !edit ? ownerOnly : !saved ? 'Resize is available after the machine is stopped with a verified save.' : undefined,
    field: edit && saved ? <Resize machine={machine} book={book} /> : <button type="button" disabled className="hosting-control">Resize</button>,
  }
}

function RemoveService({ service, edit }: { service: ProjectService; edit: boolean }) {
  const [open, setOpen] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  const allowed = edit && service.caps.place
  return (
    <>
      <button ref={trigger} type="button" disabled={!allowed} title={!allowed ? ownerOnly : undefined}
        className="hosting-control" onClick={() => setOpen(true)}>Remove</button>
      {allowed && open && <EditProject environment={service.environment} only={service.item.id} action="Remove resource"
        trigger={trigger} onClose={() => setOpen(false)} />}
    </>
  )
}

export function ProjectAppSettings({ service, detail }: { service: ProjectService; detail: AppDetail }) {
  const { node, app, machine, current, deploy, edit, capabilities } = detail
  const push = usePushDeployRow(service, detail)
  const book = useHostingPrices()
  const release = current ?? detail.history.releases[0]
  const source = release && releaseSource(release)
  const managed = release && canRedeploy(release) && capabilities.managedReleases
  const worker = node.worker
  const replicas = !worker && release && releaseKind(release) === 'github'
  const pool = release?.pool
  const maximum = pool ? new Set([node.id, ...pool]).size : app.targets?.length
  const addresses = [node.host, node.domain].filter(Boolean).join(' and ')
  const params = { sandboxId: node.id }
  // DeploymentNew pre-fills the active worker when starting a new deployment.
  // A named worker redeploy would repeat its commands without an editor.
  const change = (label: string, value?: ReactNode, available = managed) => (
    <div className="service-value">
      {value && <code>{value}</code>}
      <button type="button" className="hosting-control" disabled={!available || !deploy}
        title={!edit ? ownerOnly : !available ? 'Requires a managed release' : undefined}
        onClick={() => deploy?.(worker ? {} : { fromId: release?.id })}>{label}</button>
    </div>
  )
  const sections: Section[] = [
    { title: 'Source', rows: [
      { label: 'Repository', detail: 'Where the code comes from',
        field: change('Change', source?.repo && <span className="flex items-center gap-2"><BrandMark name="github" size={14} />{source.repo}</span>) },
      { label: 'Branch', detail: 'A new deployment uses the selected branch.', field: change('Edit and deploy', source?.ref),
        rule: 'Only owners and admins can deploy to Production.' },
      push,
      { label: 'Folder', detail: 'Where the service lives in the repository.', soon: true },
    ] },
    { title: 'Networking', rows: [
      { label: 'Public addresses', detail: worker ? 'Private workers have no public address.' : addresses || 'No public address yet.',
        field: !worker && <Link to="/hosting/apps/$sandboxId" state params={params} search={{ tab: 'domains' }}
          className="hosting-control">Manage domains</Link> },
      ...(!worker ? [{ label: 'Port', detail: 'The port where the app listens.',
        field: <code className="service-readout">{app.port || release?.port || 'Unassigned'}</code> }] : []),
      { label: 'Private address', detail: 'An internal address for other services in the project.', soon: true },
    ] },
    { title: 'Scale', rows: [
      sizeRow(machine, edit, book),
      ...(!worker ? [
        { label: 'Fewest copies', detail: 'Minimum running copies for this release.',
          rule: release?.minimum ? 'This release keeps at least ' + release.minimum + (release.minimum === 1 ? ' copy' : ' copies') + ' in Production.' : undefined,
          field: change('Edit and deploy', release?.minimum?.toString(), managed && !!replicas) },
        { label: 'Most copies', detail: 'Limited to this machine and the replicas in its pool.',
          field: change('Edit and deploy', maximum?.toString(), managed && !!replicas) },
        { label: 'Sleep when nobody visits', detail: 'Stop the app when idle.',
          rule: managed ? 'Managed releases stay running in Production.' : 'Set when publishing a port.',
          field: <button type="button" disabled className="hosting-control">{managed || app.keep_running ? 'Off' : 'Allowed'}</button> },
      ] : []),
    ], footer: <CurrentSizeEstimate machine={machine} book={book} /> },
    { title: 'Build', rows: [
      { label: 'Builder', detail: 'Choose how the source is built.', soon: true },
      { label: 'Build command', detail: 'Runs before the release starts.', field: change('Edit and deploy', excerpt(release?.build)) },
    ] },
    { title: 'Deploy', rows: [
      { label: 'Start command', detail: 'Starts the service.', field: change('Edit and deploy', excerpt(release?.start)) },
      { label: 'Before each release', detail: 'Run a command once, for example a database migration.', soon: true },
      ...(!worker ? [{ label: 'Health check', detail: 'The path checked before a new release takes over.',
        field: change('Edit and deploy', excerpt(app.health_path || release?.health_path)) }] : []),
      { label: 'Start again after a crash', detail: 'Managed releases restart automatically.',
        field: <button type="button" disabled className="hosting-control">{managed ? 'On' : 'Managed releases only'}</button> },
      ...(!worker ? [{ label: 'Release to a few people first', detail: 'Send a share of traffic to the new release.', soon: true }] : []),
    ] },
    { title: 'Config file', rows: [
      { label: 'Read settings from everstack.yaml', detail: 'Configure this service from the repository.', soon: true },
      { label: 'Copy as a file', detail: 'Save these settings in the repository.', soon: true },
    ] },
    { title: 'Remove ' + service.item.name, rows: [
      { label: 'Remove from ' + service.environment.project.name, detail: 'The service keeps running. Its database links stay in place.',
        rule: 'Only owners and admins can remove a service from Production.', field: <RemoveService service={service} edit={edit} /> },
    ] },
  ]
  return <ServiceSettings sections={sections} />
}
