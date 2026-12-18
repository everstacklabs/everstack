import { useEffect, type ReactNode } from 'react'
import { DefaultGlobalNotFound, Link, useLocation, useNavigate } from '@tanstack/react-router'
import { useQuery } from '@tanstack/react-query'
import { ChartNoAxesCombined, History, ScrollText, type LucideIcon } from 'lucide-react'
import { useProjectCapabilities } from '@/components/hosting/use-projects'
import { HostingSkeleton } from '@/components/hosting/hosting-skeleton'
import { Retry } from '@/components/hosting/detail-parts'
import { Board, BoardInProject, Skeleton as BoardSkeleton, ThingMark } from '@/components/deployments-live/deployments-live'
import { grouped, n, plural, summary } from '@/components/deployments-live/copy'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { useDeploymentsPages, useDeploymentsSettled } from '@/lib/hosting-redesign'
import { replayMask } from '@/lib/replay-privacy'
import {
  NewerGatewayError, ScopeNotFoundError, narrowScope, resolveScope, type NarrowScope, type ResolvedScope,
} from '@/server/hosting-scopes'
import type { DeploymentCard } from '@/server/hosting-deployments'
import { useLogTrail, useScopeActivity, useScopeUsage } from './adapters'
import { ProjectMark, useCrumbs } from './crumbs'
import { kindPage, kindHasFeature } from './kinds'
import { PageNotice } from './parts'
import { AddButton, LoneApp, addressesOf, useProjectEnvironment } from './project-environment'
import { ActivityFeature, LogsFeature, MetricsFeature, UsageFeature, usageAmounts, type TrailNames } from './slices'
import { featureHref, isFeature, unplacedBase, type Feature, type Scope, type ThingKind } from './scope'
import { ThingPage, thingNames, useInstanceLabel, useOverviewCards } from './thing-page'
import '@/components/hosting/hosting-page.css'
import './pages.css'

/** The kinds with a thing page in this build, in the order a bare slug is tried. */
export const PAGE_KINDS = ['app', 'worker', 'sandbox'] as const satisfies readonly ThingKind[]
export type PageKind = (typeof PAGE_KINDS)[number]

export function isPageKind(value: unknown): value is PageKind {
  return typeof value === 'string' && (PAGE_KINDS as readonly string[]).includes(value)
}

/** Features a scope page can grow in this build; the rest have no scoped read yet. */
const LIVE_FEATURES: readonly Feature[] = ['metrics', 'logs', 'activity', 'usage']

function Waiting() {
  return <div className="hosting-page"><HostingSkeleton /></div>
}

/**
 * The scoped pages exist only where the capability is confirmed; anywhere
 * else the path is unknown, exactly as on master.
 */
function Gate({ children }: { children: ReactNode }) {
  const on = useDeploymentsPages()
  const settled = useDeploymentsSettled()
  if (!on) return settled ? <DefaultGlobalNotFound /> : <Waiting />
  return <>{children}</>
}

type Resolution = { ref: NarrowScope; resolved: ResolvedScope }

/**
 * Resolves the scope the path names. A bare thing slug carries no kind, so
 * each kind with a page is tried in turn; every miss is the same 404.
 */
function useResolution(refs: (NarrowScope | undefined)[]) {
  const identity = useHostingIdentity()
  const valid = refs.filter((ref): ref is NarrowScope => !!ref)
  return useQuery({
    queryKey: ['scope-resolve', ...(identity ?? []), ...valid.map((ref) => [ref.project, ref.env ?? '', ref.kind ?? '', ref.id ?? ''].join('/'))],
    enabled: !!identity?.[2] && valid.length > 0,
    staleTime: 30_000,
    retry: false,
    queryFn: async ({ signal }): Promise<Resolution> => {
      for (const [i, ref] of valid.entries()) {
        try {
          return { ref, resolved: await resolveScope(signal, ref) }
        } catch (error) {
          if (!(error instanceof ScopeNotFoundError) || i === valid.length - 1) throw error
        }
      }
      throw new ScopeNotFoundError()
    },
  })
}

/** Moves the address to the scope's canonical path (slugs), keeping the search. */
function useCanonical(path: string | undefined) {
  const location = useLocation()
  const navigate = useNavigate()
  useEffect(() => {
    if (!path || decodeURI(location.pathname) === decodeURI(path)) return
    void navigate({ to: path as never, search: location.search as never, replace: true })
  }, [path, location.pathname, location.search, navigate])
}

function Resolving({ query, children }: { query: ReturnType<typeof useResolution>; children: (r: Resolution) => ReactNode }) {
  if (query.isPending && query.fetchStatus !== 'idle') return <Waiting />
  if (query.isError) {
    if (query.error instanceof NewerGatewayError) return <div className="hosting-page dp-page"><PageNotice title="This page needs a newer gateway">Update the gateway to see this page.</PageNotice></div>
    if (query.error instanceof ScopeNotFoundError) return <DefaultGlobalNotFound />
    return <div className="hosting-page"><Retry onRetry={() => void query.refetch()}>Couldn’t load this page.</Retry></div>
  }
  if (!query.data) return <DefaultGlobalNotFound />
  return <>{children(query.data)}</>
}

function narrowOf(r: Resolution): Extract<Scope, { level: 'narrow' }> {
  return { level: 'narrow', ref: r.ref, resolved: r.resolved, base: r.resolved.path }
}

function production(r: ResolvedScope) {
  return r.environment?.kind === 'production'
}

/** May this caller change things at this scope (Production asks for more). */
function canChange(r: ResolvedScope) {
  return r.can.write && (!production(r) || r.can.production)
}

function trailNames(r: ResolvedScope, instance: string, cards: DeploymentCard[] = []): TrailNames {
  const env = r.crumbs.find((crumb) => crumb.path === `${r.crumbs[0]?.path}/${r.environment?.slug}`)
  const thing = r.resource && cards.find((card) => card.thing.kind === r.resource!.kind && card.thing.id === r.resource!.id)
  return {
    instance,
    environment: r.environment && env ? {
      label: `${r.project.name}, ${r.environment.name}`, to: `${env.path}/logs`,
      mark: <ProjectMark cards={cards.filter((card) => card.thing.project?.id === r.project.id)} size={14} />,
    } : undefined,
    resource: r.resource ? { label: r.resource.name, mark: thing && <ThingMark card={thing} size={14} /> } : undefined,
  }
}

// ---------------------------------------------------------------------------
// The project page: one project in one environment.

const featureIcons: Record<'logs' | 'usage' | 'activity', LucideIcon> = { logs: ScrollText, usage: ChartNoAxesCombined, activity: History }

function FeatureRow({ scope, where }: { scope: Scope; where: string }) {
  const trail = useLogTrail(scope)
  const usage = useScopeUsage(scope)
  const activity = useScopeActivity(scope, 50)
  const lines = trail.data?.find((step) => step.level === 'environment')
  const total = usage.data?.available ? usageAmounts(usage.data.usage)?.total : undefined
  const today = activity.data?.filter((row) => new Date(row.at).toDateString() === new Date().toDateString()).length
  const items: { feature: 'logs' | 'usage' | 'activity'; count?: string }[] = [
    ...(trail.available ? [{ feature: 'logs' as const, count: lines?.count != null ? `${plural(lines.count, 'line')} last hour` : undefined }] : []),
    ...(usage.available && usage.data?.available !== false ? [{ feature: 'usage' as const, count: total }] : []),
    ...(activity.available ? [{ feature: 'activity' as const, count: today !== undefined ? `${n(today)} today` : undefined }] : []),
  ]
  if (!items.length) return null
  return (
    <nav className="dp-frow" aria-label="Features here">
      <span className="dp-meta" {...replayMask}>At {where}</span>
      {items.map(({ feature, count }) => {
        const Icon = featureIcons[feature]
        return (
          <Link key={feature} to={featureHref(scope, feature) as never} className="dp-fq">
            <Icon aria-hidden size={14} />{feature === 'logs' ? 'Logs' : feature === 'usage' ? 'Usage' : 'Activity'}
            {count && <span className="dp-meta">{count}</span>}
          </Link>
        )
      })}
    </nav>
  )
}

/** "shop.example.dev, help.example.dev and 2 more". */
function domainWords(domains: string[]) {
  return domains.length > 2 ? `${domains.slice(0, 2).join(', ')} and ${n(domains.length - 2)} more` : domains.join(', ')
}

/** Which environment this is, where it answers, and what the project costs this month so far. */
function ProjectLine({ r, scope, domains }: { r: ResolvedScope; scope: Scope; domains: string[] }) {
  const usage = useScopeUsage(scope)
  const total = usage.data?.available ? usageAmounts(usage.data.usage)?.total : undefined
  return (
    <div className="dp-pline">
      <div><span className="dp-meta">Environment</span><span {...replayMask}>{r.environment?.name}</span></div>
      {!!domains.length && <div><span className="dp-meta">Domains</span><span className="min-w-0 truncate" {...replayMask}>{domainWords(domains)}</span></div>}
      {total && <div><span className="dp-meta">This month</span><span>{total} so far</span></div>}
    </div>
  )
}

/** The project's mark is the same at each of its environments, and in the sidebar. */
function ofProject(cards: DeploymentCard[] | undefined, r: ResolvedScope) {
  return cards?.filter((card) => card.thing.project?.id === r.project.id) ?? []
}

function inScope(card: DeploymentCard, r: ResolvedScope) {
  return card.thing.project?.id === r.project.id && card.thing.environment_id === r.environment?.id
}

function ProjectHeader({ r, count, slim, cards, actions }: { r: ResolvedScope; count?: number; slim?: boolean; cards: DeploymentCard[]; actions?: ReactNode }) {
  const env = r.environment?.name ?? ''
  if (slim) {
    return (
      <div className="dp-head dp-head-slim">
        <ProjectMark cards={cards} size={22} />
        <Link to={r.path as never} className="dp-head-name" {...replayMask}>{r.project.name}</Link>
        <span className="dp-hst" {...replayMask}>{env}</span>
      </div>
    )
  }
  return (
    <div className="dp-head">
      <ProjectMark cards={cards} size={34} />
      <div className="dp-head-col">
        <h1 {...replayMask}>{r.project.name}</h1>
        <div className="dp-head-line">
          {count !== undefined && <span className="dp-hst" {...replayMask}>{plural(count, 'thing')} in {env}</span>}
        </div>
      </div>
      <span className="flex-1" />
      <span className="dp-head-actions">{actions}</span>
    </div>
  )
}

function ProjectPage({ r: res }: { r: Resolution }) {
  const r = res.resolved
  const scope = narrowOf(res)
  const cards = useOverviewCards()
  useCrumbs(r, cards.data?.cards)
  const { environment, caps } = useProjectEnvironment(r)
  const mine = cards.data?.cards.filter((card) => inScope(card, r)) ?? []
  const addresses = addressesOf(environment, mine)
  const groups = grouped(mine)
  const { lead, rest } = summary(groups)
  const now = cards.data ? new Date(cards.data.now) : new Date()
  const where = `${r.project.name}, ${r.environment?.name ?? ''}`
  return (
    <div className="hosting-page dp-page" data-testid="project-page">
      <ProjectHeader r={r} count={cards.data ? mine.length : undefined} cards={ofProject(cards.data?.cards, r)}
        actions={<AddButton key={r.project.id} r={r} environment={environment} caps={caps} />} />
      <ProjectLine r={r} scope={scope} domains={[...new Set(addresses.values())]} />
      <FeatureRow scope={scope} where={where} />
      {cards.isPending ? <BoardSkeleton />
        : cards.isError ? <Retry onRetry={() => void cards.refetch()}>Couldn’t load what runs here.</Retry>
          : mine.length === 0 ? <p className="dp-say">Nothing runs in {r.environment?.name ?? 'this environment'} yet.</p>
            : (
              <>
                <p className="dp-say" {...replayMask}>{lead && <b>{lead} </b>}{rest}</p>
                <BoardInProject value><Board overview={{ ...cards.data, cards: mine }} groups={groups} now={now}
                  lone={(props) => <LoneApp {...props} environment={environment} address={addresses.get(props.card.thing.id)} />} /></BoardInProject>
              </>
            )}
    </div>
  )
}

function EnvFeaturePage({ r: res, feature }: { r: Resolution; feature: Feature }) {
  const r = res.resolved
  const scope = narrowOf(res)
  const instance = useInstanceLabel()
  const back = { to: r.path, label: r.project.name }
  const cards = useOverviewCards()
  useCrumbs(r, cards.data?.cards, feature)
  const body = feature === 'logs' ? <LogsFeature scope={scope} full back={back} names={trailNames(r, instance, cards.data?.cards)} machineNames={thingNames(cards.data?.cards)} />
    : feature === 'activity' ? <ActivityFeature scope={scope} full back={back} own={r.project.name} />
      : feature === 'usage' ? <UsageFeature scope={scope} full back={back} />
        : <MetricsFeature scope={scope} chart full back={back} />
  return (
    <div className="hosting-page dp-page" data-testid="project-feature" data-feature={feature}>
      <ProjectHeader r={r} slim cards={ofProject(cards.data?.cards, r)} />
      {body}
    </div>
  )
}

export function ProjectScopeRoute({ project, env, feature }: { project: string; env: string; feature?: string }) {
  return <Gate><ProjectScope project={project} env={env} feature={feature} /></Gate>
}

function ProjectScope({ project, env, feature }: { project: string; env: string; feature?: string }) {
  const known = feature === undefined || (isFeature(feature) && LIVE_FEATURES.includes(feature))
  const query = useResolution(known ? [narrowScope({ project, env })] : [])
  useCanonical(query.data ? query.data.resolved.path + (feature ? `/${feature}` : '') : undefined)
  if (!known) return <DefaultGlobalNotFound />
  return (
    <Resolving query={query}>
      {(r) => feature ? <EnvFeaturePage r={r} feature={feature as Feature} /> : <ProjectPage r={r} />}
    </Resolving>
  )
}

// ---------------------------------------------------------------------------
// One thing in a project.

export function ThingScopeRoute(props: { project: string; env: string; thing: string; feature?: string; kind?: string }) {
  return <Gate><ThingScope {...props} /></Gate>
}

function ThingScope({ project, env, thing, feature, kind }: { project: string; env: string; thing: string; feature?: string; kind?: string }) {
  const instance = useInstanceLabel()
  const order = isPageKind(kind) ? [kind, ...PAGE_KINDS.filter((k) => k !== kind)] : [...PAGE_KINDS]
  const query = useResolution(order.map((k) => narrowScope({ project, env, kind: k, id: thing })))
  const resource = query.data?.resolved.resource
  const known = feature === undefined || (isFeature(feature) && (!resource || kindHasFeature(resource.kind, feature)))
  useCanonical(query.data && known ? query.data.resolved.path + (feature ? `/${feature}` : '') : undefined)
  if (feature !== undefined && !isFeature(feature)) return <DefaultGlobalNotFound />
  return (
    <Resolving query={query}>
      {(r) => {
        const res = r.resolved.resource
        if (!res || !kindPage(res.kind) || !known) return <DefaultGlobalNotFound />
        return (
          <PlacedThing
            r={r.resolved}
            scope={narrowOf(r)}
            thing={{ kind: res.kind as ThingKind, id: res.id, name: res.name }}
            feature={feature as Feature | undefined}
            canChange={canChange(r.resolved)}
            production={production(r.resolved)}
            envLabel={r.resolved.environment?.name ?? ''}
            instance={instance}
          />
        )
      }}
    </Resolving>
  )
}

function PlacedThing({ r, instance, ...props }: { r: ResolvedScope; instance: string } & Omit<Parameters<typeof ThingPage>[0], 'names'>) {
  const cards = useOverviewCards().data?.cards
  useCrumbs(r, cards, props.feature)
  return <ThingPage {...props} names={trailNames(r, instance, cards)} />
}

// ---------------------------------------------------------------------------
// A thing in no project: its own machine reads, "Not in a project".

export function UnplacedRoute({ kind, id, feature }: { kind: string; id: string; feature?: string }) {
  return <Gate><Unplaced kind={kind} id={id} feature={feature} /></Gate>
}

function Unplaced({ kind, id, feature }: { kind: string; id: string; feature?: string }) {
  const cards = useOverviewCards()
  const instance = useInstanceLabel()
  const caps = useProjectCapabilities(true)
  if (!isPageKind(kind) || (feature !== undefined && !(isFeature(feature) && kindHasFeature(kind, feature)))) return <DefaultGlobalNotFound />
  if (cards.isPending) return <Waiting />
  if (cards.isError) return <div className="hosting-page"><Retry onRetry={() => void cards.refetch()}>Couldn’t load this page.</Retry></div>
  // Only a thing the overview shows this caller, in no project, readable.
  const card = cards.data.cards.find((c) => c.thing.kind === kind && c.thing.id === id && !c.thing.project && !c.restricted)
  if (!card) return <DefaultGlobalNotFound />
  const base = unplacedBase(kind, id)
  const scope: Scope = { level: 'thing', kind, sandboxId: id, name: card.thing.name, base }
  return (
    <ThingPage
      scope={scope}
      thing={{ kind, id, name: card.thing.name }}
      feature={feature as Feature | undefined}
      canChange={!!caps.data?.write}
      production={false}
      envLabel="Not in a project"
      names={{ instance }}
    />
  )
}
