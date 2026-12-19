import { useEffect, type ReactNode } from 'react'
import { DefaultGlobalNotFound, Link, useLocation, useNavigate } from '@tanstack/react-router'
import { useQuery, type QueryClient } from '@tanstack/react-query'
import { ChartNoAxesCombined, History, ScrollText, type LucideIcon } from 'lucide-react'
import { useProjectCapabilities } from '@/components/hosting/use-projects'
import { HostingSkeleton } from '@/components/hosting/hosting-skeleton'
import { Retry } from '@/components/hosting/detail-parts'
import { Board, BoardInProject, Skeleton as BoardSkeleton, ThingMark } from '@/components/deployments-live/deployments-live'
import { Undecided } from '@/components/deployments-live/undecided'
import { grouped, n, plural, summary } from '@/components/deployments-live/copy'
import { SUFFIX, projectPlace, thingPlace, useOpened, type Place as OpenedPlace } from '@/components/deployments-live/places'
import { ProjectStar } from '@/components/deployments-live/star'
import { useDeploymentsPagesAwaited } from '@/hooks/use-deployments-awaited'
import { useHostingIdentity } from '@/hooks/use-hosting-capabilities'
import { useDeploymentsPages, useDeploymentsSettled } from '@/lib/hosting-redesign'
import { replayMask } from '@/lib/replay-privacy'
import {
  NewerGatewayError, ScopeNotFoundError, narrowScope, resolveScope, type NarrowScope, type ResolvedScope,
} from '@/server/hosting-scopes'
import type { DeploymentCard, DeploymentsOverview } from '@/server/hosting-deployments'
import { useLogTrail, useScopeActivity, useScopeUsage } from './adapters'
import { ProjectMark, useCrumbs, useUnplacedCrumbs } from './crumbs'
import { kindPage, kindHasFeature } from './kinds'
import { PageNotice } from './parts'
import { AddButton, LoneApp, addressesOf, useProjectEnvironment } from './project-environment'
import { gone, refused } from './reads'
import { ActivityFeature, LogsFeature, MetricsFeature, UsageFeature, lastRead, lineCount, usageAmounts, usageWords, type TrailNames } from './slices'
import { featureHref, isFeature, thingBase, unplacedBase, type Feature, type Scope, type ThingKind } from './scope'
import { ThingPage, thingNames, useInstanceLabel, useOverviewCards, type ThingIdentity } from './thing-page'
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
 * The scoped pages exist only where the capability is confirmed; where the
 * gateway says it is off, or the read failed for a person never known to
 * have Deployments, the path is unknown, exactly as on master.
 */
function Gate({ children }: { children: ReactNode }) {
  const on = useDeploymentsPages()
  const awaited = useDeploymentsPagesAwaited()
  const settled = useDeploymentsSettled()
  if (on) return <>{children}</>
  if (awaited) return <Undecided />
  return settled ? <DefaultGlobalNotFound /> : <Waiting />
}

type Resolution = { ref: NarrowScope; resolved: ResolvedScope }

type Place = { project: string; env: string; thing?: string; kind?: string }

/** The kind of a thing the path names by id, where the overview already says it. */
function kindInView(client: QueryClient, identity: readonly unknown[], id: string) {
  for (const [, data] of client.getQueriesData<DeploymentsOverview>({ queryKey: ['deployments-overview', ...identity] })) {
    const found = data?.cards.find((card) => card.thing.id === id && isPageKind(card.thing.kind))
    if (found) return found.thing.kind
  }
  return undefined
}

/**
 * Resolves the scope the path names. A bare thing slug carries no kind, so
 * each kind with a page is tried in turn, the likely one first; every miss
 * is the same 404.
 */
function useResolution(place: Place | undefined) {
  const identity = useHostingIdentity()
  const keyOf = (p: Place) => ['scope-resolve', ...(identity ?? []), p.project, p.env, p.thing ?? '', p.kind ?? '']
  return useQuery({
    queryKey: keyOf(place ?? { project: '', env: '' }),
    enabled: !!identity?.[2] && !!place,
    staleTime: 30_000,
    retry: false,
    queryFn: async ({ signal, client }): Promise<Resolution> => {
      const { project, env, thing, kind } = place!
      const likely = thing ? kind ?? kindInView(client, identity!, thing) : undefined
      const refs = (thing ? [...PAGE_KINDS].sort((a, b) => Number(b === likely) - Number(a === likely)).map((k) => narrowScope({ project, env, kind: k, id: thing }))
        : [narrowScope({ project, env })]).filter((ref): ref is NarrowScope => !!ref)
      for (const ref of refs) {
        try {
          const found = { ref, resolved: await resolveScope(signal, ref) }
          const { project: p, environment: e, resource: r } = found.resolved
          // The address is about to move to these names: it has its answer.
          if (e) client.setQueryData(keyOf({ project: p.slug, env: e.slug, thing: r?.slug, kind }), found)
          return found
        } catch (error) {
          if (!(error instanceof ScopeNotFoundError)) throw error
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
  // A page already shown stays through a failed look-up. It goes only when
  // the gateway says this caller no longer has it.
  if (query.isError && (!query.data || gone(query.error) || refused(query.error) || query.error instanceof NewerGatewayError)) {
    if (query.error instanceof NewerGatewayError) return <div className="hosting-page dp-page"><PageNotice title="This page needs a newer gateway">Update the gateway to see this page.</PageNotice></div>
    if (gone(query.error)) return <DefaultGlobalNotFound />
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
  const bill = usage.data?.available ? usageAmounts(usage.data.usage) : undefined
  // An old reading can say nothing of today.
  const today = activity.lastRead ? undefined : activity.data?.filter((row) => new Date(row.at).toDateString() === new Date().toDateString()).length
  // All of the rows given are today's, and there are more: so may those be.
  const most = !!activity.more && today === activity.data?.length
  const items: { feature: 'logs' | 'usage' | 'activity'; count?: string }[] = [
    ...(trail.available && !trail.refused ? [{ feature: 'logs' as const, count: lines?.count != null ? `${lineCount(lines)} ${lines.count === 1 ? 'line' : 'lines'}${trail.lastRead ? `, ${lastRead(trail.lastRead).toLowerCase()}` : ' last hour'}` : undefined }] : []),
    ...(usage.available && !usage.refused && usage.data?.available !== false ? [{ feature: 'usage' as const, count: bill?.charge ?? (bill?.estimate && `est. ${bill.estimate}`) }] : []),
    ...(activity.available && !activity.refused ? [{ feature: 'activity' as const, count: today !== undefined ? `${n(today)}${most ? '+' : ''} today` : undefined }] : []),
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

/** Which environment this is, where it answers, and what this month is charged so far. */
function ProjectLine({ r, scope, domains }: { r: ResolvedScope; scope: Scope; domains: string[] }) {
  const usage = useScopeUsage(scope)
  return (
    <div className="dp-pline">
      <div><span className="dp-meta">Environment</span><span {...replayMask}>{r.environment?.name}</span></div>
      {!!domains.length && <div><span className="dp-meta">Domains</span><span className="min-w-0 truncate" {...replayMask}>{domainWords(domains)}</span></div>}
      {usage.data?.available && <div><span className="dp-meta">This month</span><span>{usageWords(usage.data)}</span></div>}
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

/** A project page counts as opening the project, once the cards that give its logo were read or failed. */
function useProjectOpened(r: ResolvedScope, cards: ReturnType<typeof useOverviewCards>, feature?: Feature) {
  useOpened(cards.isPending ? undefined : projectPlace(r.project, cards.data?.cards, feature && SUFFIX[feature]))
}

function ProjectPage({ r: res }: { r: Resolution }) {
  const r = res.resolved
  const scope = narrowOf(res)
  const cards = useOverviewCards()
  useProjectOpened(r, cards)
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
        actions={<><ProjectStar project={r.project} /><AddButton key={r.project.id} r={r} environment={environment} caps={caps} /></>} />
      <ProjectLine r={r} scope={scope} domains={[...new Set(addresses.values())]} />
      <FeatureRow scope={scope} where={where} />
      {cards.isPending ? <BoardSkeleton />
        : !cards.data ? <Retry onRetry={() => void cards.refetch()}>Couldn’t load what runs here.</Retry>
          : mine.length === 0 ? <p className="dp-say">Nothing runs in {r.environment?.name ?? 'this environment'} yet.</p>
            : (
              <>
                <p className="dp-say" {...replayMask}>{lead && <b>{lead} </b>}{rest}</p>
                <BoardInProject value><Board overview={{ ...cards.data, cards: mine }} groups={groups} now={now}
                  lone={(props) => <LoneApp {...props} environment={environment} address={addresses.get(props.card.thing.id)} />} /></BoardInProject>
              </>
            )}
      {cards.data?.truncated && <p className="dp-empty">This instance has more things than this page can look through, so some may be missing.</p>}
    </div>
  )
}

function EnvFeaturePage({ r: res, feature }: { r: Resolution; feature: Feature }) {
  const r = res.resolved
  const scope = narrowOf(res)
  const instance = useInstanceLabel()
  const back = { to: r.path, label: r.project.name }
  const cards = useOverviewCards()
  useProjectOpened(r, cards, feature)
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
  const query = useResolution(known ? { project, env } : undefined)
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
  const query = useResolution({ project, env, thing, kind: isPageKind(kind) ? kind : undefined })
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

/**
 * The thing as Pinned and Recent keep it: the card's own name and logo, and
 * this environment's page, which a truncated or failed entry cannot give.
 */
function placedPlace(r: ResolvedScope, thing: ThingIdentity, cards: DeploymentCard[] = []): OpenedPlace {
  const card = cards.find((c) => c.thing.kind === thing.kind && c.thing.id === thing.id) ?? { group: 'quiet' as const, thing }
  return {
    ...thingPlace(card, true), name: thing.name,
    page: r.environment && thingBase(r.project.slug, r.environment.id, thing.id),
  }
}

function PlacedThing({ r, instance, ...props }: { r: ResolvedScope; instance: string } & Omit<Parameters<typeof ThingPage>[0], 'names' | 'place'>) {
  const overview = useOverviewCards()
  const cards = overview.data?.cards
  useCrumbs(r, cards, props.feature)
  const place = placedPlace(r, props.thing, cards)
  useOpened(overview.isPending ? undefined : { ...place, suffix: props.feature && SUFFIX[props.feature] })
  return <ThingPage {...props} place={place} names={trailNames(r, instance, cards)} />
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
  // Only a thing the overview shows this caller, in no project, readable.
  const card = cards.data?.cards.find((c) => c.thing.kind === kind && c.thing.id === id && !c.thing.project && !c.restricted)
  const known = isPageKind(kind) && (feature === undefined || (isFeature(feature) && kindHasFeature(kind, feature)))
  useOpened(card && known ? thingPlace(card, true, feature ? SUFFIX[feature] : undefined) : undefined)
  useUnplacedCrumbs(known ? card : undefined, unplacedBase(kind, id), feature as Feature | undefined)
  if (!isPageKind(kind) || (feature !== undefined && !(isFeature(feature) && kindHasFeature(kind, feature)))) return <DefaultGlobalNotFound />
  if (cards.isPending) return <Waiting />
  if (!cards.data) return <div className="hosting-page"><Retry onRetry={() => void cards.refetch()}>Couldn’t load this page.</Retry></div>
  if (!card) {
    // Past the list's limit, "not found" would be a guess.
    return cards.data.truncated
      ? <div className="hosting-page dp-page"><PageNotice title="This page can’t be opened from here">This instance has more things than this page can look through.</PageNotice></div>
      : <DefaultGlobalNotFound />
  }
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
      place={thingPlace(card, true)}
    />
  )
}
