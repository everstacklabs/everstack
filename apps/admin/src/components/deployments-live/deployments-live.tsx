import { createContext, useContext, useState, type ReactNode } from 'react'
import { Link } from '@tanstack/react-router'
import { ArrowRight, Box, ChevronRight, Cog, FolderGit2, FolderOpen, Globe, Plus } from 'lucide-react'
import ubuntu from '@/assets/logos/ubuntu.svg'
import { DatabaseLogo } from '@/components/deployments/sandbox/deployments/database-controls'
import { ReleaseImage } from '@/components/hosting/app-card'
import { Retry } from '@/components/hosting/detail-parts'
import { frameworkFor, FrameworkLogo } from '@/components/hosting/framework-logo'
import { useStartPalette } from '@/components/hosting/start-palette'
import { useInstallations, useRepositories } from '@/components/hosting/start-github'
import { useProjectCapabilities } from '@/components/hosting/use-projects'
import { useMyAccess } from '@/hooks/auth/use-my-access'
import { getActiveOrgId } from '@/lib/active-org'
import { replayMask } from '@/lib/replay-privacy'
import { cn } from '@/lib/utils'
import type { ProjectCapabilities } from '@/server/hosting-policy'
import { DEFAULT_RANGE, type DeploymentCard, type DeploymentsOverview, type DeploymentsRange } from '@/server/hosting-deployments'
import { releaseImageUrl } from '@/server/sandbox-app'
import {
  asleepTitle, changedTitle, chip, copies, grouped, kindLabel, links, number, overviewRange, quietNote, quietOrder, RANGES, sentence, subline,
  summary, target, when, where, type ChangedTitle, type Grouped,
} from './copy'
import { useDeploymentsPages } from '@/lib/hosting-redesign'
import { useDeploymentsEntry } from './use-deployments'
import '@/components/hosting/hosting-page.css'
import './deployments-live.css'

const closed: ProjectCapabilities = { redesign: false, enabled: false, write: false, production: false, place: false, remove: false }

/**
 * A thing's real logo: the app's own icon from its release when it stored
 * one, else the framework or image it runs, or its service.
 */
/** Inside one project's page the cards drop "in shop": the page already says where. */
export const BoardInProject = createContext(false)

function useWhere(card: DeploymentCard) {
  return useContext(BoardInProject) && card.thing.project ? kindLabel(card.thing.kind) : where(card)
}

export function ThingMark({ card, size = 20 }: { card: DeploymentCard; size?: number }) {
  const fallback = <BaseMark card={card} size={size} />
  const iconUrl = card.icon_release && (card.thing.kind === 'app' || card.thing.kind === 'worker')
    ? releaseImageUrl(card.thing.id, card.icon_release, 'icon') : undefined
  if (!iconUrl) return fallback
  const org = getActiveOrgId()
  return (
    <span style={{ width: size, height: size }} className="dl-icon relative grid shrink-0 place-items-center overflow-hidden">
      <ReleaseImage key={`${org}:${iconUrl}`} url={iconUrl} org={org} icon>{fallback}</ReleaseImage>
    </span>
  )
}

function BaseMark({ card, size }: { card: DeploymentCard; size: number }) {
  const { kind, image, framework: label } = card.thing
  const className = 'shrink-0'
  const style = { width: size, height: size }
  if (kind === 'postgres' || kind === 'redis') return <span style={style} className="grid place-items-center"><DatabaseLogo kind={kind} className="size-full" /></span>
  if (kind === 'bucket') return <FolderOpen aria-hidden style={style} className={cn(className, 'text-brand-main-300')} />
  if (kind === 'site') return <Globe aria-hidden style={style} className={cn(className, 'text-brand-main-300')} />
  if (kind === 'sandbox')
    return image === 'ubuntu' ? <img alt="" src={ubuntu} style={style} className={className} />
      : <Box aria-hidden style={style} className={cn(className, 'text-brand-main-300')} />
  const framework = frameworkFor(label) ?? frameworkFor(image)
  if (framework) return <span style={style} className="grid shrink-0 place-items-center"><FrameworkLogo framework={framework} className="size-full" /></span>
  const Icon = kind === 'worker' ? Cog : Globe
  return <Icon aria-hidden style={style} className={cn(className, 'text-brand-main-300')} />
}

function Preview({ card, size }: { card: DeploymentCard; size: 'face' | 'thumb' }) {
  const release = card.preview_release
  if (!release) return null
  const org = getActiveOrgId()
  const url = releaseImageUrl(card.thing.id, release, 'preview')
  if (!url) return null
  return (
    <span className={cn('dl-preview', size === 'face' ? 'dl-preview-face' : 'dl-preview-thumb')} aria-hidden>
      <ReleaseImage key={`${org}:${url}`} url={url} org={org}>{null}</ReleaseImage>
    </span>
  )
}

function CardLinks({ card }: { card: DeploymentCard }) {
  const items = links(card, useDeploymentsPages())
  if (!items.length) return null
  return (
    <span className="dl-links">
      {items.map((link) => (
        <Link key={link.to} to={link.to as never} className="dl-link">
          {link.label}<ArrowRight aria-hidden size={13} />
        </Link>
      ))}
    </span>
  )
}

/**
 * One card: header (logo, name, New, where, chip), the one number in words,
 * one sentence, then links. Needs you shows the page preview beside the
 * number; Changed is compact with a small preview in the header.
 */
export function DeployCard({ card, now, range = DEFAULT_RANGE, solo = false }: { card: DeploymentCard; now: Date; range?: DeploymentsRange; solo?: boolean }) {
  const pages = useDeploymentsPages()
  const needs = card.group === 'needs_you'
  const status = chip(card)
  const preview = !!card.preview_release && (card.thing.kind === 'app' || card.thing.kind === 'site')
  const head = (
    <header className="dl-head">
      <ThingMark card={card} />
      <div className="dl-name">
        <span className="dl-title">
          <Link to={target(card, pages) as never} className="dl-open">{card.thing.name}</Link>
          {needs && card.new && <span className="dl-new">New</span>}
        </span>
        <span className="dl-meta">{useWhere(card)}</span>
      </div>
      {!needs && preview && <Preview card={card} size="thumb" />}
      {status && <span className={cn('dl-chip', status.tone && `es-tone-${status.tone}`)} data-tone={status.tone}>{status.label}</span>}
    </header>
  )
  const figure = number(card, now, range)
  const served = copies(card)
  const face = needs ? (
    preview ? (
      <div className="dl-face">
        <Preview card={card} size="face" />
        <div className="dl-facts">
          <span className="dl-number">{figure}</span>
          {/* The header already names the project; a failing number already says when. */}
          {card.release && card.rule !== 'failing' && <span className="dl-meta">Live since {when(card.release.at, now)}</span>}
          {served && <span className="dl-meta">{served}</span>}
        </div>
      </div>
    ) : (
      <div className="dl-facts">
        <p className="dl-number dl-big">{figure}</p>
        {served && <span className="dl-meta">{served}</span>}
      </div>
    )
  ) : <p className="dl-number">{figure}</p>
  const say = sentence(card, now)
  const words = needs ? (
    <>
      {say && <p className="dl-say">{say}</p>}
      {!!links(card, pages).length && <div className="dl-actions"><CardLinks card={card} /></div>}
    </>
  ) : say ? <p className="dl-say">{say}{'\u2003'}<CardLinks card={card} /></p> : null
  return (
    <article className={cn('dl-card', needs ? 'dl-needs' : 'dl-changed', solo && 'dl-solo')} data-testid="deploy-card" data-group={card.group}>
      {solo ? <><div className="dl-solo-l">{head}{face}</div><div className="dl-solo-r">{words}</div></> : <>{head}{face}{words}</>}
    </article>
  )
}

export type KnownFact = { label: string; value: ReactNode }

/** With `known`, the card takes the row alone: its number on the left, what is known of it on the right. */
export function QuietCard({ card, now, range, known }: { card: DeploymentCard; now: Date; range: DeploymentsRange; known?: KnownFact[] }) {
  const pages = useDeploymentsPages()
  const figure = number(card, now, range)
  const head = (
    <header className="dl-head">
      <ThingMark card={card} />
      <div className="dl-name">
        <span className="dl-title"><Link to={target(card, pages) as never} className="dl-open">{card.thing.name}</Link></span>
        <span className="dl-meta">{useWhere(card)}</span>
      </div>
      {!known && <span className="dl-figure">{figure}</span>}
    </header>
  )
  if (!known) return <article className="dl-card dl-quiet" data-testid="deploy-card" data-group="quiet">{head}</article>
  return (
    <article className="dl-card dl-quiet dl-solo" data-testid="deploy-card" data-group="quiet">
      <div className="dl-solo-l">
        {head}
        <div className={cn(card.preview_release && 'dl-face')}>
          <Preview card={card} size="face" />
          <p className="dl-number">{figure}</p>
        </div>
      </div>
      <dl className="dl-known">
        {known.map((fact) => <div key={fact.label}><dt>{fact.label}</dt><dd>{fact.value}</dd></div>)}
      </dl>
    </article>
  )
}

/** Sandboxes asleep all live on the Sandboxes page; a mix has no one page. */
function asleepPage(cards: DeploymentCard[]) {
  return cards.every((card) => card.thing.kind === 'sandbox') ? '/deployments/sandboxes' : undefined
}

function AsleepCard({ cards }: { cards: DeploymentCard[] }) {
  const pages = useDeploymentsPages()
  const page = asleepPage(cards)
  const title = asleepTitle(cards)
  return (
    <article className="dl-card dl-quiet" data-testid="deploy-card" data-group="quiet">
      <header className="dl-head">
        <span className="dl-stack">{cards.slice(0, 3).map((card) => <ThingMark key={card.thing.id} card={card} size={16} />)}</span>
        <div className="dl-name">
          <span className="dl-title">{page ? <Link to={page} className="dl-open">{title}</Link> : title}</span>
          <span className="dl-meta">
            {cards.map((card, i) => (
              <span key={card.thing.kind + '/' + card.thing.id}>
                {i > 0 && ', '}<Link to={target(card, pages) as never} className="dl-inline">{card.thing.name}</Link>
              </span>
            ))}
          </span>
        </div>
        <span className="dl-figure">Disk only</span>
      </header>
    </article>
  )
}

function layout(count: number) {
  return count === 1 ? 'solo' : count === 2 ? 'pair' : 'many'
}

// Group names are fixed product text, never customer content.
type GroupTitle = 'Needs you' | ChangedTitle | 'Running quietly'

function Group({ title, count, extra, children }: { title: GroupTitle; count: number; extra?: ReactNode; children: ReactNode }) {
  return (
    <section className="dl-group" aria-label={title}>
      <h2><span>{title}</span><span className="dl-count">{count}</span>{extra}</h2>
      {children}
    </section>
  )
}

function Cards({ cards, now, range }: { cards: DeploymentCard[]; now: Date; range: DeploymentsRange }) {
  const lay = layout(cards.length)
  return (
    <div className={cn('dl-grid', `dl-${lay}`)}>
      {cards.map((card) => <DeployCard key={card.thing.kind + '/' + card.thing.id} card={card} now={now} range={range} solo={lay === 'solo'} />)}
    </div>
  )
}

/** On a project's page quiet things stay cards up to this many; past it, names. */
export const QUIET_CARDS_MAX = 8

/**
 * Running quietly on a project's page: one card each, its one figure on
 * the right. A single app has the row to itself and says more.
 */
function QuietInProject({ cards, now, range, lone }: { cards: DeploymentCard[]; now: Date; range: DeploymentsRange; lone?: LoneCard }) {
  const only = cards.length === 1 && !cards[0].restricted && (cards[0].thing.kind === 'app' || cards[0].thing.kind === 'worker') ? cards[0] : undefined
  return (
    <Group title="Running quietly" count={cards.length}>
      <div className={cn('dl-grid', `dl-${layout(cards.length)}`)}>
        {only && lone ? lone({ card: only, now, range })
          : quietOrder(cards).map((card) => <QuietCard key={card.thing.kind + '/' + card.thing.id} card={card} now={now} range={range} />)}
      </div>
    </Group>
  )
}

/**
 * Running quietly: every thing by name, sleeping ones last with a muted
 * "asleep"; "Show as cards" opens them, the sleeping ones as one card.
 */
function Quiet({ cards, now, overview }: { cards: DeploymentCard[]; now: Date; overview: DeploymentsOverview }) {
  const pages = useDeploymentsPages()
  const [open, setOpen] = useState(false)
  const range = overviewRange(overview)
  const awake = cards.filter((card) => !card.asleep)
  const asleep = cards.filter((card) => card.asleep)
  const toggle = <button type="button" className="dl-toggle" onClick={() => setOpen((v) => !v)} aria-expanded={open}>{open ? 'Fold' : 'Show as cards'}</button>
  const extra = open ? <><span className="dl-note">{quietNote(overview, now)}</span>{toggle}</> : toggle
  return (
    <Group title="Running quietly" count={open ? awake.length + (asleep.length ? 1 : 0) : cards.length} extra={extra}>
      {open ? (
        <div className={cn('dl-grid', `dl-${layout(awake.length + (asleep.length ? 1 : 0))}`)}>
          {awake.map((card) => <QuietCard key={card.thing.kind + '/' + card.thing.id} card={card} now={now} range={range} />)}
          {!!asleep.length && <AsleepCard cards={asleep} />}
        </div>
      ) : (
        <div className="dl-names">
          {quietOrder(cards).map((card) => (
            <Link key={card.thing.kind + '/' + card.thing.id} to={target(card, pages) as never} className="dl-name-chip">
              <ThingMark card={card} size={16} /><span>{card.thing.name}</span>
              {card.asleep && <span className="dl-meta">asleep</span>}
            </Link>
          ))}
        </div>
      )}
    </Group>
  )
}

/** 6 hours, 24 hours, 7 days: the window for every card's number and sentence. */
function RangeControl({ range, onRange }: { range: DeploymentsRange; onRange: (range: DeploymentsRange) => void }) {
  return (
    <div className="dl-seg" role="group" aria-label="Time range">
      {RANGES.map((r) => (
        <button key={r.value} type="button" aria-pressed={r.value === range} className={cn(r.value === range && 'dl-on')}
          onClick={() => onRange(r.value)}>{r.label}</button>
      ))}
    </div>
  )
}

function Header({ lead, rest, sub, actions }: { lead?: string; rest: string; sub?: string; actions?: ReactNode }) {
  return (
    <header className="dl-header">
      <div className="min-w-0 flex-1">
        <h1>Deployments</h1>
        <p className="dl-summary">{lead && <b>{lead} </b>}{rest}</p>
        {sub && <p className="dl-sub">{sub}</p>}
      </div>
      {actions && <div className="dl-actions-head">{actions}</div>}
    </header>
  )
}

/** Draws a project's only quiet app; its page has reads the board does not. */
export type LoneCard = (props: { card: DeploymentCard; now: Date; range: DeploymentsRange }) => ReactNode

export function Board({ overview, groups, now, lone }: { overview: DeploymentsOverview; groups: Grouped; now: Date; lone?: LoneCard }) {
  const range = overviewRange(overview)
  const asCards = useContext(BoardInProject) && groups.quiet.length <= QUIET_CARDS_MAX
  return (
    <div className="dl-board">
      {!!groups.needs.length && <Group title="Needs you" count={groups.needs.length}><Cards cards={groups.needs} now={now} range={range} /></Group>}
      {!!groups.changed.length && (
        <Group title={changedTitle(overview)} count={groups.changed.length}>
          <Cards cards={groups.changed} now={now} range={range} />
        </Group>
      )}
      {!!groups.quiet.length && (asCards
        ? <QuietInProject cards={groups.quiet} now={now} range={range} lone={lone} />
        : <Quiet cards={groups.quiet} now={now} overview={overview} />)}
    </div>
  )
}

const kinds = [
  { title: 'Sandbox', detail: 'A Linux machine you can shell into. Sleeps when idle.', lands: 'Sandboxes', mark: <img alt="" src={ubuntu} className="size-5" />, page: { kind: 'sandbox' } as const },
  { title: 'Database', detail: 'Postgres or Redis, private to your apps.', lands: 'a project', mark: <><DatabaseLogo kind="postgres" className="size-4" /><DatabaseLogo kind="redis" className="size-4" /></>, page: { kind: 'database' } as const },
  { title: 'Function', detail: 'Code that runs on a request or a schedule.', lands: 'Functions', mark: <FrameworkMark name="node" />, to: '/deployments/functions' },
  { title: 'Site', detail: 'Static pages at their own address.', lands: 'Sites', mark: <Globe aria-hidden className="size-5 text-brand-main-300" />, to: '/sites' },
  { title: 'Bucket', detail: 'Files, with a public or private address.', lands: 'Storage', mark: <FolderOpen aria-hidden className="size-5 text-brand-main-300" />, page: { kind: 'bucket' } as const },
]

// GitHub reports a language, not a framework: JavaScript and TypeScript
// repositories run on Node.
const languages: Record<string, string> = { javascript: 'node', typescript: 'node' }

function FrameworkMark({ name }: { name: string }) {
  const framework = frameworkFor(languages[name.toLowerCase()] ?? name)
  return framework ? <FrameworkLogo framework={framework} className="size-5" />
    : <FolderGit2 aria-hidden className="size-5 text-brand-main-300" />
}

function Repositories({ caps, open }: { caps: ProjectCapabilities; open: ReturnType<typeof useStartPalette>['open'] }) {
  const installs = useInstallations()
  const first = installs.list.data?.[0]
  const repos = useRepositories(first?.installationId ?? '', '', 1)
  const list = (repos.data?.repositories ?? []).slice(0, 4)
  return (
    <section className="dl-start">
      <h2>From GitHub {first && <span className="dl-meta">{first.accountLogin}</span>}</h2>
      {list.map((repo) => (
        <div key={repo.fullName} className="dl-row">
          <FrameworkMark name={repo.language} />
          <span className="dl-row-text"><b>{repo.name}</b><span className="dl-meta">{repo.language || 'Repository'}{repo.private ? ', private' : ''}</span></span>
          <button type="button" className="hosting-control" disabled={!caps.place}
            onClick={() => open({ kind: 'configure', repo: { fullName: repo.fullName, installationId: first!.installationId, private: repo.private, language: repo.language, branch: repo.defaultBranch } })}>
            Deploy
          </button>
        </div>
      ))}
      {!list.length && (
        <div className="dl-row">
          <span className="dl-row-text"><b>Connect a repository</b><span className="dl-meta">Deploy from GitHub, or paste a public link.</span></span>
          <button type="button" className="hosting-control" disabled={!caps.place} onClick={() => open({ kind: 'github' })}>Choose</button>
        </div>
      )}
    </section>
  )
}

function Newcomer({ caps, open }: { caps: ProjectCapabilities; open: ReturnType<typeof useStartPalette>['open'] }) {
  return (
    <>
      <div className="dl-ghost">Your first deploy appears here as a card: the page it serves, the one number that matters, and one sentence about what changed.</div>
      <div className="dl-newcomer">
        <Repositories caps={caps} open={open} />
        <section className="dl-start">
          <h2>Or start with</h2>
          {kinds.map((kind) => {
            const body = (
              <>
                <span className="dl-kind-mark">{kind.mark}</span>
                <span className="dl-row-text"><b>{kind.title}</b><span className="dl-meta">{kind.detail}</span></span>
                <span className="dl-meta dl-lands">Lands in {kind.lands}</span>
                <ChevronRight aria-hidden size={15} className="text-brand-main-400" />
              </>
            )
            return kind.to ? (
              <Link key={kind.title} to={kind.to as never} className="dl-row dl-choice">{body}</Link>
            ) : (
              <button key={kind.title} type="button" className="dl-row dl-choice" disabled={!caps.place} onClick={() => open(kind.page)}>{body}</button>
            )
          })}
        </section>
      </div>
    </>
  )
}

export function Skeleton() {
  return (
    <div className="dl-board" aria-busy="true" aria-label="Loading">
      <div className="dl-grid dl-many">{[1, 2, 3].map((key) => <div key={key} className="dl-card dl-skeleton" />)}</div>
    </div>
  )
}

/** The Deployments entry page. */
export function DeploymentsLive() {
  const access = useMyAccess()
  const canRead = access.isSuccess && !access.data.unavailable &&
    (!access.data.enforced || access.data.permissions.includes('sandboxes.read'))
  const capsQuery = useProjectCapabilities(canRead)
  const caps = capsQuery.data ? { ...closed, ...capsQuery.data, feature: capsQuery.data.feature ?? (() => false) } : { ...closed, feature: () => false }
  const palette = useStartPalette(caps)
  const [range, setRange] = useState<DeploymentsRange>(DEFAULT_RANGE)
  const overview = useDeploymentsEntry(range)
  const deploy = caps.write ? (
    <button type="button" className="hosting-control" onClick={palette.toggle}><Plus aria-hidden size={15} />Deploy</button>
  ) : undefined
  let body: ReactNode
  if (overview.isError && !overview.data) {
    body = <><Header rest="Couldn’t load what is running." actions={deploy} /><Retry onRetry={overview.refetch}>Couldn’t load Deployments.</Retry></>
  } else if (!overview.data) {
    body = <><Header rest="Checking what is running…" actions={deploy} /><Skeleton /></>
  } else if (!overview.data.cards.length) {
    body = <><Header rest="Nothing is running yet. Deploy one thing and this page starts showing what changed and what needs you." actions={deploy} /><Newcomer caps={caps} open={palette.open} /></>
  } else {
    const now = new Date(overview.data.now)
    const groups = grouped(overview.data.cards)
    const { lead, rest } = summary(groups)
    // The control shows the range asked for at once; the cards keep the
    // range they were counted for until the new read lands.
    const actions = <><RangeControl range={range} onRange={setRange} />{deploy}</>
    body = (
      <>
        <Header lead={lead} rest={rest} sub={subline(overview.data, groups, now)} actions={actions} />
        <Board overview={overview.data} groups={groups} now={now} />
        {overview.data.truncated && <p className="dl-sub">Showing the first 500 of each kind.</p>}
      </>
    )
  }
  return (
    <div className="hosting-page deployments-live" {...replayMask}>
      {body}
      {palette.dialog}
    </div>
  )
}
