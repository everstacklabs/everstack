import { useLayoutEffect, useMemo, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { DefaultGlobalNotFound, Link, useNavigate } from '@tanstack/react-router'
import { ArrowLeft, RefreshCw } from 'lucide-react'
import { ui } from '@everstack/ui'
import { SkelBlock, SkelLine } from '@everstack/ui/rows'
import { useHostingKey, usePublishHosting } from '@/components/layout/shell/hosting-scope'
import { replayMask } from '@/lib/replay-privacy'
import type { ProjectCapabilities } from '@/server/hosting-policy'
import { ProjectError, type Environment } from '@/server/hosting-projects'
import { UsageError, type ProjectUsage, type UsageFilters, type UsageScope } from '@/server/hosting-usage'
import { DetailMessage, Retry } from './detail-parts'
import { ProjectSummary } from './hosting-summary'
import { domainsFor } from './map-facts'
import { projectMap, kinds } from './project-model'
import { pendingProject, projectInfo, usePublishProject } from './project-navigation'
import { StartPalette } from './start-palette'
import { UsageBreakdown, UsageCoverage } from './usage-breakdown'
import { monthName } from './usage-format'
import { UsageAllowances, UsageAmounts, UsageCutoff } from './usage-summary'
import { productionQuery } from './use-projects'
import { useProjectUsage, useUsageAccess } from './use-usage'
import './hosting-page.css'
import './project.css'
import './project-usage.css'

const { Select, SelectTrigger, SelectValue, SelectContent, SelectItem } = ui
type Filters = { search: UsageFilters & { invalid?: true }; onChange: (next: UsageFilters) => void }
type Control = 'UTC month' | 'Environment' | 'Service'

function Filter({ label, value, items, change }: {
  label: Control; value: string; items: { id: string; name: string }[]; change: (id: string) => void
}) {
  return (
    <Select value={value} onValueChange={change}>
      <SelectTrigger aria-label={label} className="usage-select" size="sm"><SelectValue /></SelectTrigger>
      <SelectContent align="start" className="usage-options" collisionPadding={10} {...replayMask}>
        {items.map((item) => <SelectItem key={item.id} value={item.id} textValue={item.name}>{item.name}</SelectItem>)}
      </SelectContent>
    </Select>
  )
}

const all = '*'

// Old placements can lack a display name. Number them consistently across
// the filter menu and the rows, including when an environment is selected.
function namedReport(report: ProjectUsage) {
  return {
    ...report,
    environments: report.environments.map((item, index) => ({
      ...item, name: item.name || 'Unnamed environment ' + (index + 1),
    })),
    components: report.components.map((item, index) => ({
      ...item, name: item.name || 'Unnamed ' + kinds[item.kind].toLowerCase() + ' ' + (index + 1),
    })),
  }
}

function UsageControls({ report, current, search, onChange }: {
  report: ReturnType<typeof namedReport>; current: string; search: UsageFilters
  onChange: (next: UsageFilters, control: Control) => void
}) {
  const months = Array.from(new Set([current, report.month, ...report.months])).sort().reverse()
  const envs = report.environments.map(({ name, environment_id }) => ({ id: environment_id, name }))
  const services = report.components.filter((item) => !search.environment_id || item.environment_id === search.environment_id)
  const choices = services.map((item) => {
    const env = envs.find((entry) => entry.id === item.environment_id)
    return { id: item.environment_id + '/' + item.component_id,
      name: !search.environment_id && envs.length > 1 ? item.name + ' · ' + env?.name : item.name }
  })
  const service = services.find((item) => item.component_id === search.component_id)
  return (
    <div className="usage-filters" role="group" aria-label="Usage filters">
      <Filter label="UTC month" value={report.month} items={months.map((id) => ({ id, name: monthName(id) }))}
        change={(month) => onChange({ month: month === current ? undefined : month }, 'UTC month')} />
      <Filter label="Environment" value={search.environment_id ?? all} items={[{ id: all, name: 'All environments' }, ...envs]}
        change={(id) => onChange({ month: search.month, environment_id: id === all ? undefined : id }, 'Environment')} />
      <Filter label="Service" value={service ? service.environment_id + '/' + service.component_id : all}
        items={[{ id: all, name: 'All services' }, ...choices]}
        change={(id) => {
          const picked = services.find((item) => item.environment_id + '/' + item.component_id === id)
          onChange({ month: search.month, environment_id: picked?.environment_id ?? search.environment_id,
            component_id: picked?.component_id }, 'Service')
        }} />
      {(search.environment_id || search.component_id) &&
        <button className="start-quiet" type="button" onClick={() => onChange({ month: search.month }, 'Environment')}>Clear filters</button>}
    </div>
  )
}

function Loading() {
  return (
    <div role="status" aria-label="Loading usage" className="grid gap-4" aria-busy="true">
      <SkelLine className="h-7 w-2/3" /><SkelBlock className="h-24 rounded-[11px]" />
      <SkelBlock className="h-44 rounded-[11px]" />
    </div>
  )
}

function Pending({ slug }: { slug: string }) {
  usePublishHosting(pendingProject(slug))
  return <div className="hosting-page"><Loading /></div>
}

function UsageContent({ environment, scope, caps, search, onChange }: Filters & {
  environment: Environment; scope: UsageScope; caps: ProjectCapabilities
}) {
  const { project } = environment
  const key = useHostingKey()
  const navigate = useNavigate()
  const [palette, setPalette] = useState(false)
  const model = useMemo(() => projectMap(environment), [environment])
  const hint = { slug: project.slug, id: project.id, scope: JSON.stringify(key) }
  const creation = usePublishProject({
    ...projectInfo(environment, model, caps, hint.scope), active: 'usage', crumb: 'Usage',
    start: () => setPalette((open) => !open),
    settings: caps.write || caps.remove ? () => void navigate({
      to: '/hosting/$project/production', params: { project: project.slug }, state: { hostingSettings: hint },
    }) : undefined,
  }, caps)
  const usage = useProjectUsage(scope, project.id, search)
  const { error } = usage
  const report = useMemo(() => usage.report && namedReport(usage.report), [usage.report])
  const container = useRef<HTMLDivElement>(null)
  const returnFocus = useRef<Control | null>(null)
  useLayoutEffect(() => {
    if (!report || !returnFocus.current) return
    // Never move focus away from a control chosen while the GET was pending.
    if (document.activeElement === document.body) {
      container.current?.querySelector<HTMLButtonElement>('[aria-label="' + returnFocus.current + '"]')?.focus()
    }
    returnFocus.current = null
  }, [report])
  const live = report?.month === scope.currentMonth && !search.component_id
    && (!search.environment_id || search.environment_id === environment.id)
  const missing = error instanceof UsageError && (error.status === 400 || error.status === 404)
  const denied = error instanceof UsageError && (error.status === 401 || error.status === 403)
  return (
    <div ref={container} className="hosting-page project-usage project-service" {...replayMask}>
      <header className="usage-heading">
        <div className="min-w-0 flex-1">
          <h1 className="text-lg leading-6 font-semibold tracking-[-0.012em] text-brand-main-50">Usage</h1>
          <Link to="/hosting/$project/production" params={{ project: project.slug }}
            className="start-meta inline-flex max-w-full items-center gap-1 hover:underline">
            <ArrowLeft size={13} className="shrink-0" aria-hidden /><span className="truncate">{project.name}</span>
          </Link>
        </div>
        {report && <div className="usage-cutoff"><UsageCutoff data={report} />
          {report.closed && <span>Closed month</span>}
        </div>}
        <button className="hosting-control" type="button" aria-label="Refresh usage" title="Refresh usage"
          disabled={usage.fetching} onClick={usage.refresh}><RefreshCw size={14} aria-hidden /></button>
      </header>
      {error ? (
        <div className="grid justify-items-start gap-3">
          <Retry onRetry={usage.refresh}>{missing ? 'Usage not found for this selection.'
            : denied ? 'Couldn’t verify your access to usage.' : 'Couldn’t load usage.'}</Retry>
          {(search.environment_id || search.component_id || search.month) &&
            <button className="hosting-control" type="button" onClick={() => onChange({})}>Reset filters</button>}
        </div>
      ) : !report ? <Loading /> : <>
        <UsageControls report={report} current={scope.currentMonth} search={search} onChange={(next, control) => {
          returnFocus.current = control
          onChange(next)
        }} />
        <UsageCoverage report={report} showPrices={scope.prices} />
        <UsageAmounts data={report} />
        <UsageAllowances data={report} />
        <UsageBreakdown key={JSON.stringify([project.id, report.month, search])} report={report}
          rows={usage.rows} more={usage.more} fetching={usage.fetching} />
        {live && <section className="usage-live" aria-label="Live overview">
          <h2>Live overview</h2>
          <ProjectSummary environment={environment} domains={domainsFor(model.map.apps)} project={hint} />
        </section>}
      </>}
      {creation || (palette && <StartPalette environment={environment} caps={caps} onClose={() => setPalette(false)} />)}
    </div>
  )
}

export function ProjectUsagePage({ slug, search, onChange }: Filters & { slug: string }) {
  const { key, scope, caps, pending } = useUsageAccess(true)
  const production = useQuery({
    ...productionQuery(key, scope && !search.invalid ? slug : ''), refetchInterval: 30_000, staleTime: 0,
  })
  if (pending) return <div className="hosting-page"><Loading /></div>
  if (!scope || !caps.isSuccess) return <DefaultGlobalNotFound />
  if (search.invalid) return <DetailMessage title="Invalid usage filters">
    <button className="hosting-control" type="button" onClick={() => onChange({})}>Reset filters</button>
  </DetailMessage>
  if (production.isError) {
    const missing = production.error instanceof ProjectError && production.error.reason === 'missing'
    return <DetailMessage title={missing ? 'Project not found' : 'Couldn’t load the project'}
      retry={missing ? undefined : production.refetch} />
  }
  // A slug may now belong to another project. Confirm the binding before
  // using an ID retained from the list or an earlier visit.
  if (!production.isSuccess || !production.isFetchedAfterMount) return <Pending slug={slug} />
  return <UsageContent key={production.data.project.id} environment={production.data} caps={caps.data}
    scope={scope} search={search} onChange={onChange} />
}
