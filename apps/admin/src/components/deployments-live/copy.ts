import { thingBase, unplacedBase } from '@/components/deployments-pages/scope'
import { DEFAULT_RANGE, type DeploymentCard, type DeploymentKind, type DeploymentsOverview, type DeploymentsRange, type RequestCount } from '@/server/hosting-deployments'

// Every word on a card comes from here, so the copy budget is tested in one
// place: the number at most 40 characters, a Needs you sentence at most 110,
// a Changed sentence at most 90.
export const COPY_BUDGET = { number: 40, needs: 110, changed: 90 } as const

/** The page's time ranges, in the order the control shows them. */
export const RANGES: readonly { value: DeploymentsRange; label: RangeLabel }[] = [
  { value: '6h', label: '6 hours' },
  { value: '24h', label: '24 hours' },
  { value: '7d', label: '7 days' },
]

export type RangeLabel = '6 hours' | '24 hours' | '7 days'

export function rangeLabel(range: DeploymentsRange = DEFAULT_RANGE): RangeLabel {
  return RANGES.find((r) => r.value === range)?.label ?? '24 hours'
}

/** The range the gateway counted; an older gateway counts 24 hours. */
export function overviewRange(overview: DeploymentsOverview): DeploymentsRange {
  return overview.window ?? DEFAULT_RANGE
}

const KIND: Record<DeploymentKind, string> = {
  app: 'App', worker: 'Worker', sandbox: 'Sandbox', postgres: 'Postgres', redis: 'Redis',
  site: 'Site', bucket: 'Bucket', function: 'Function',
}

export function kindLabel(kind: DeploymentKind) {
  return KIND[kind] ?? 'Resource'
}

const count = new Intl.NumberFormat('en-GB')
const compact = new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 })

/** 2,814 in full; from 100,000 up, 123K or 4.5M so a line stays short. */
export function n(value: number) {
  return value >= 100_000 ? compact.format(value) : count.format(value)
}

export function plural(value: number, one: string, many = one + 's') {
  return `${n(value)} ${value === 1 ? one : many}`
}

export function bytes(value: number) {
  if (value < 1024) return plural(value, 'byte')
  const units = ['KB', 'MB', 'GB', 'TB']
  let size = value / 1024
  let unit = 0
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024
    unit++
  }
  return `${size >= 10 ? Math.round(size) : Math.round(size * 10) / 10} ${units[unit]}`
}

/** 13:38 today, "yesterday at 18:40", "12 Dec at 09:00" before that. */
export function when(iso: string, now: Date) {
  const at = new Date(iso)
  const time = at.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
  const day = (d: Date) => new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime()
  const days = Math.round((day(now) - day(at)) / 86_400_000)
  if (days <= 0) return time
  if (days === 1) return `yesterday at ${time}`
  return `${at.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })} at ${time}`
}

/** "at 13:38" today, "yesterday at 18:40", "on 12 Dec at 09:00". */
function atTime(iso: string, now: Date) {
  const text = when(iso, now)
  if (!text.includes(' at ')) return `at ${text}`
  return text.startsWith('yesterday') ? text : `on ${text}`
}

/** "App in shop", "Worker in shop, staging", "Sandbox, not in a project". */
export function where(card: DeploymentCard) {
  const { kind, project, environment, preview } = card.thing
  if (!project) return `${kindLabel(kind)}, not in a project`
  return `${kindLabel(kind)} in ${project.name}${preview && environment ? `, ${environment}` : ''}`
}

export type Tone = 'bad' | 'warn' | undefined

/** The one status chip of a Needs you or Changed card. */
export function chip(card: DeploymentCard): { label: string; tone: Tone } | undefined {
  if (card.group === 'quiet') return undefined
  switch (card.rule) {
    case 'failing': return { label: 'Failing', tone: 'bad' }
    case 'release_failed': return { label: 'Release failed', tone: 'bad' }
    case 'shipped': return { label: 'Shipped', tone: undefined }
    case 'published': return { label: 'Published', tone: undefined }
    case 'variable_changed': return { label: 'Variable changed', tone: undefined }
    case 'added': return { label: 'Added', tone: undefined }
    case 'linked': return { label: 'Linked', tone: undefined }
    case 'unlinked': return { label: 'Unlinked', tone: undefined }
    case 'created': return { label: 'Created', tone: undefined }
    default: return undefined
  }
}

/** "today" for the default range, else "in 6 hours", "in 7 days". */
function within(range: DeploymentsRange) {
  return range === DEFAULT_RANGE ? 'today' : `in ${rangeLabel(range)}`
}

function traffic(hour: RequestCount | undefined, day: RequestCount | undefined, range: DeploymentsRange) {
  if (hour?.requests) {
    const errors = hour.failed ? `, ${plural(hour.failed, 'error')}` : ', no errors'
    return hour.requests >= 60
      ? `${n(Math.round(hour.requests / 60))} requests a minute${errors}`
      : `${plural(hour.requests, 'request')} this hour${errors}`
  }
  if (day?.requests) {
    const head = `${plural(day.requests, 'request')} ${within(range)}`
    const full = `${head}, ${day.failed ? plural(day.failed, 'error') : 'no errors'}`
    return full.length <= COPY_BUDGET.number ? full : `${head}, with errors`
  }
  return `No requests ${within(range)}`
}

/**
 * The release serving a thing. A card for a failed release carries that
 * failed one instead, which never went live, so there it is unknown.
 */
export function liveRelease(card: DeploymentCard) {
  return card.rule === 'release_failed' ? undefined : card.release
}

/** The one number that matters, in words, over the page's range. */
export function number(card: DeploymentCard, now: Date, range: DeploymentsRange = DEFAULT_RANGE): string {
  const { kind } = card.thing
  if (card.rule === 'failing' && card.since_release && card.release) {
    // The release can be from yesterday: say so, dropping the clock time
    // only when the figure would not fit.
    const failed = plural(card.since_release.failed, 'failed request')
    const at = when(card.release.at, now)
    const full = `${failed} since ${at.replace(' at ', ' ')}`
    if (full.length <= COPY_BUDGET.number) return full
    return `${failed} since ${at.replace(/ at .*$/, '')}`
  }
  // A private machine says only its state: its counts were not given.
  if (card.restricted) return card.asleep ? 'Asleep' : card.status ? card.status[0].toUpperCase() + card.status.slice(1) : 'Running'
  if (card.rule === 'release_failed')
    return card.release ? `Started ${when(card.release.at, now).replace(' at ', ' ')}, never went live` : 'The newest release never went live'
  switch (kind) {
    case 'app':
    case 'worker':
      return traffic(card.last_hour, card.day, range)
    case 'sandbox':
      return card.asleep ? 'Asleep' : 'Running'
    case 'bucket':
      return `${bytes(card.bytes ?? 0)} in ${plural(card.objects ?? 0, 'file')}`
    case 'site':
      return card.files === undefined ? 'Not published yet' : `${plural(card.files, 'file')}, ${bytes(card.bytes ?? 0)}`
    default:
      return card.status ? card.status[0].toUpperCase() + card.status.slice(1) : 'Running'
  }
}

/** One sentence with the story behind the number. */
export function sentence(card: DeploymentCard, now: Date): string {
  const at = card.at ? atTime(card.at, now) : 'recently'
  const who = card.actor
  const project = card.thing.project?.name ?? 'the project'
  switch (card.rule) {
    case 'failing': {
      const since = card.since_release
      if (!since || !card.release) return 'Requests are failing.'
      const first = `${n(since.failed)} of ${n(since.requests)} requests failed since the release ${atTime(card.release.at, now)}.`
      const hour = card.last_hour
      const still = hour?.requests ? ` In the last hour ${n(hour.failed)} of ${n(hour.requests)} failed.` : ''
      const budget = card.group === 'needs_you' ? COPY_BUDGET.needs : COPY_BUDGET.changed
      return (first + still).length <= budget ? first + still : first
    }
    case 'release_failed':
      return 'It stopped before it was served, so nothing switched over.'
    case 'shipped':
      return who ? `${who} shipped a release ${at}.` : `A new release went live ${at}.`
    case 'variable_changed':
      return who ? `${who} changed ${card.variable || 'a variable'} ${at}.` : `${card.variable || 'A variable'} changed ${at}.`
    case 'added':
      return who ? `${who} added it to ${project} ${at}.` : `Added to ${project} ${at}.`
    case 'linked':
      return who ? `${who} linked a database ${at}.` : `A database was linked ${at}.`
    case 'unlinked':
      return who ? `${who} unlinked a database ${at}.` : `A database was unlinked ${at}.`
    case 'published':
      return `Published ${at}.`
    case 'created':
      return who ? `${who} created it ${at}.` : `Created ${at}.`
    default:
      return ''
  }
}

export type CardLink = { label: string; to: string }

const PAGE_KINDS: readonly DeploymentKind[] = ['app', 'worker', 'sandbox']

/**
 * The thing's own scoped page, where the deployments_pages capability is
 * on: inside its project's environment, or "Not in a project" for an app
 * or worker in none. A sandbox in no project keeps its console.
 */
export function thingPage(card: DeploymentCard): string | undefined {
  const { kind, id, project, environment_id } = card.thing
  if (card.restricted || !PAGE_KINDS.includes(kind)) return undefined
  if (project && environment_id) return thingBase(project.slug, environment_id, id)
  if (!project && kind !== 'sandbox') return unplacedBase(kind, id)
  return undefined
}

/** Where the whole card goes: the thing's page. */
export function target(card: DeploymentCard, pages = false): string {
  const { kind, id } = card.thing
  // Its own page answers 404 to this caller; the machine list shows it.
  if (card.restricted) return '/deployments/sandboxes'
  const page = pages ? thingPage(card) : undefined
  if (page) return page
  switch (kind) {
    case 'app':
    case 'worker':
      return `/hosting/apps/${encodeURIComponent(id)}`
    case 'sandbox':
      return `/deployments/sandboxes/${encodeURIComponent(id)}`
    case 'postgres':
    case 'redis':
      return `/hosting/databases/${encodeURIComponent(id)}`
    case 'site':
      return '/sites'
    case 'bucket':
      return '/storage/overview'
    case 'function':
      return '/deployments/functions'
    default:
      return '/deployments'
  }
}

/** "2 copies" under a failing number: how many machines serve the release. */
export function copies(card: DeploymentCard): string | undefined {
  if (card.rule !== 'failing' || !card.copies) return undefined
  return plural(card.copies, 'copy', 'copies')
}

/**
 * The folded sleeping things in Running quietly: "3 sandboxes asleep" when
 * they are all one kind, else "4 asleep".
 */
export function asleepTitle(cards: DeploymentCard[]): string {
  const kinds = new Set(cards.map((card) => card.thing.kind))
  if (kinds.size !== 1) return `${n(cards.length)} asleep`
  const kind = cards[0].thing.kind
  const noun = kind === 'sandbox' ? ['sandbox', 'sandboxes'] : [kindLabel(kind).toLowerCase(), kindLabel(kind).toLowerCase() + 's']
  return `${plural(cards.length, noun[0], noun[1])} asleep`
}

/** At most two links, each naming where it lands. */
export function links(card: DeploymentCard, pages = false): CardLink[] {
  const { kind, id } = card.thing
  const app = kind === 'app' || kind === 'worker'
  const page = pages ? thingPage(card) : undefined
  const release = card.release && app
    ? `/hosting/apps/${encodeURIComponent(id)}/releases/${encodeURIComponent(card.release.id)}` : undefined
  switch (card.rule) {
    case 'failing':
      return [
        { label: 'Logs', to: page ? `${page}/logs` : `/deployments/sandboxes/${encodeURIComponent(id)}/logs` },
        ...(release ? [{ label: 'The release', to: release }] : []),
      ]
    case 'release_failed':
      return release ? [{ label: 'Release log', to: release }] : []
    case 'shipped':
      return release ? [{ label: 'The release', to: release }] : []
    case 'variable_changed':
      return app ? [{ label: 'Activity', to: page ? `${page}/activity` : `/deployments/sandboxes/${encodeURIComponent(id)}/activity` }] : []
    default:
      return []
  }
}

export type Grouped = {
  needs: DeploymentCard[]
  changed: DeploymentCard[]
  quiet: DeploymentCard[]
}

/** The server orders cards; this only splits them, keeping that order. */
export function grouped(cards: DeploymentCard[]): Grouped {
  return {
    needs: cards.filter((c) => c.group === 'needs_you'),
    changed: cards.filter((c) => c.group === 'changed'),
    quiet: cards.filter((c) => c.group === 'quiet'),
  }
}

function list(parts: string[]) {
  if (parts.length < 2) return parts.join('')
  return `${parts.slice(0, -1).join(', ')} and ${parts[parts.length - 1]}`
}

/** R1's two cases, in the summary, whichever group the card sits in. */
function failPhrase(card: DeploymentCard) {
  if (card.rule === 'failing')
    return card.since_release
      ? `${card.thing.name} has failed ${plural(card.since_release.failed, 'request')} since its last release`
      : `requests to ${card.thing.name} are failing`
  return `a release of ${card.thing.name} failed`
}

const isFailure = (card: DeploymentCard) => card.rule === 'failing' || card.rule === 'release_failed'


function changePhrase(card: DeploymentCard) {
  const name = card.thing.name
  if (isFailure(card)) return failPhrase(card)
  switch (card.rule) {
    case 'shipped': return card.actor ? `${card.actor} shipped ${name}` : `${name} shipped`
    case 'published': return `${name} was published`
    case 'variable_changed': return card.actor ? `${card.actor} changed a variable on ${name}` : `a variable changed on ${name}`
    case 'added': return `${name} was added`
    case 'linked': return `${name} got a database`
    case 'unlinked': return `${name} lost a database`
    case 'created': return `${name} was created`
    default: return `${name} changed`
  }
}

/** The bold lead and the rest of the summary sentence. */
export function summary(groups: Grouped): { lead: string; rest: string } {
  const { needs, changed } = groups
  if (needs.length) {
    const lead = needs.length === 1 ? '1 thing needs you.' : `${n(needs.length)} things need you.`
    const shown = needs.slice(0, 3).map(failPhrase)
    if (needs.length > 3) shown.push(`${n(needs.length - 3)} more`)
    const rest = list(shown)
    return { lead, rest: rest[0].toUpperCase() + rest.slice(1) + '.' }
  }
  if (!changed.length) return { lead: '', rest: 'Nothing needs you, and nothing changed.' }
  // While R1 runs in shadow its cards sit under Changed: lead with them,
  // and never open with "Nothing needs you" over a failing app.
  const ordered = [...changed.filter(isFailure), ...changed.filter((card) => !isFailure(card))]
  const shown = ordered.slice(0, 2).map(changePhrase)
  const more = changed.length > 2 ? `, and ${n(changed.length - 2)} more changed` : ''
  const text = `${list(shown)}${more}; everything else ran as usual.`
  if (changed.some(isFailure)) return { lead: '', rest: text[0].toUpperCase() + text.slice(1) }
  return { lead: '', rest: `Nothing needs you. ${text}` }
}

/** "5 changed since your last visit, yesterday at 18:40. 9 running quietly." */
export function subline(overview: DeploymentsOverview, groups: Grouped, now: Date) {
  const changed = groups.changed.length
  const quiet = groups.quiet.length
  const visit = overview.last_visit
    ? `${n(changed)} changed since your last visit, ${when(overview.last_visit, now)}.`
    : `${n(changed)} changed in the last ${rangeLabel(overviewRange(overview))}.`
  return `${visit} ${n(quiet)} running quietly.`
}

export type ChangedTitle = 'Changed since your last visit' | `Changed in the last ${RangeLabel}`

/** The Changed group starts at the last visit, or on a first visit at the range. */
export function changedTitle(overview: DeploymentsOverview): ChangedTitle {
  return overview.last_visit ? 'Changed since your last visit' : `Changed in the last ${rangeLabel(overviewRange(overview))}`
}

const RANGE_MS: Record<DeploymentsRange, number> = { '6h': 6 * 3_600_000, '24h': 24 * 3_600_000, '7d': 7 * 24 * 3_600_000 }

/**
 * What Running quietly can truly say. Quiet means nothing changed since
 * the Changed group starts. That covers the whole range only when the last
 * visit is older than the range, or there is none.
 */
export function quietNote(overview: DeploymentsOverview, now: Date): `No changes in ${RangeLabel}.` | 'No changes since your last visit.' {
  const range = overviewRange(overview)
  const start = now.getTime() - RANGE_MS[range]
  if (!overview.last_visit || new Date(overview.last_visit).getTime() <= start) return `No changes in ${rangeLabel(range)}.`
  return 'No changes since your last visit.'
}

/** Running quietly by name: awake things first, then the sleeping ones, each keeping the server's order. */
export function quietOrder(cards: DeploymentCard[]): DeploymentCard[] {
  return [...cards.filter((card) => !card.asleep), ...cards.filter((card) => card.asleep)]
}
