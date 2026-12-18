/**
 * What a sandbox's raw fields mean, in the words the console shows.
 *
 * Everything here is pure: a row in, plain words out. The list, the pre-start
 * screen, Activity and Network all read the same functions, so a state or a
 * size is never worded two ways. Nothing in this file invents a value the API
 * did not return: a missing field gives an empty phrase, not a default.
 */
import type { SandboxInstance, SandboxTemplate } from '@/server/sandbox'
import { phaseIsBusy, phaseIsRunning, phaseIsStopped, sandboxPhase, type SandboxPhase } from './lifecycle'

export { phaseIsBusy, sandboxPhase, type SandboxPhase }

export type SandboxTone = 'ok' | 'warn' | 'bad' | 'idle'

const PHASE_LABEL: Record<SandboxPhase, string> = {
  starting: 'Starting',
  started: 'Started',
  idle: 'Idle',
  sleeping: 'Sleeping',
  unknown: 'Unknown',
  stopping: 'Stopping',
  stopped: 'Stopped',
  archiving: 'Archiving',
  archived: 'Archived',
  error: 'Error',
  deleting: 'Deleting',
  deleted: 'Deleted',
}

const PHASE_TONE: Record<SandboxPhase, SandboxTone> = {
  starting: 'warn',
  started: 'ok',
  idle: 'ok',
  sleeping: 'idle',
  unknown: 'idle',
  stopping: 'warn',
  stopped: 'idle',
  archiving: 'warn',
  archived: 'idle',
  error: 'bad',
  deleting: 'warn',
  deleted: 'idle',
}

export const phaseLabel = (phase: SandboxPhase) => PHASE_LABEL[phase]
export const phaseTone = (phase: SandboxPhase) => PHASE_TONE[phase]

/** The name people use. Never an internal id. */
export function sandboxTitle(inst: Pick<SandboxInstance, 'name' | 'shortCode'> | undefined): string {
  return inst?.name?.trim() || inst?.shortCode?.trim() || 'This sandbox'
}

const ERROR_SENTENCES: Record<string, string> = {
  vm_not_found: 'Its machine went away.',
  boot_timeout: 'It took too long to start.',
  create_failed: 'It could not be created.',
  start_failed: 'It could not be started.',
  restore_failed: 'Its files could not be brought back.',
  archive_failed: 'It could not be archived.',
  image_pull_failed: 'Its image could not be downloaded.',
  out_of_capacity: 'There was no room to start it.',
  health_check_failed: 'It stopped answering.',
}

/** Why a sandbox is in error, as a sentence. Unknown reasons get a generic one. */
export function errorSentence(reason: string | undefined): string {
  const key = reason?.trim().toLowerCase() ?? ''
  return ERROR_SENTENCES[key] ?? 'Something went wrong while it was running.'
}

// ─── Size, image, network ───────────────────────────────────────────

export interface SandboxSpec {
  cpu?: number
  memoryMb?: number
  diskMb?: number
}

export interface SandboxSizeOption {
  id: string
  cpu: number
  memoryMb: number
  diskMb: number
}

function configNumber(config: Record<string, unknown> | undefined, keys: string[]): number | undefined {
  for (const key of keys) {
    const value = config?.[key]
    const parsed = typeof value === 'string' && value.trim() ? Number(value) : value
    if (typeof parsed === 'number' && Number.isFinite(parsed) && parsed > 0) return parsed
  }
  return undefined
}

function configText(config: Record<string, unknown> | undefined, keys: string[]): string | undefined {
  for (const key of keys) {
    const value = config?.[key]
    if (typeof value === 'string' && value.trim()) return value.trim()
  }
  return undefined
}

export function sandboxSpec(inst: Pick<SandboxInstance, 'config'>): SandboxSpec {
  return {
    cpu: configNumber(inst.config, ['cpuLimit', 'cpu_limit', 'cpu']),
    memoryMb: configNumber(inst.config, ['memoryMb', 'memory_mb']),
    diskMb: configNumber(inst.config, ['diskMb', 'disk_mb']),
  }
}

/** 512 → "512 MB", 1024 → "1 GB", 1536 → "1.5 GB". */
export function memoryWords(mb: number | undefined): string {
  if (!mb) return ''
  if (mb < 1024) return `${mb} MB`
  const gb = mb / 1024
  return `${Number.isInteger(gb) ? gb : gb.toFixed(1)} GB`
}

/** "1 vCPU, 1 GB", with "memory" and the disk when `long`. */
export function specWords(spec: SandboxSpec, long = false): string {
  const memory = memoryWords(spec.memoryMb)
  const parts = [
    spec.cpu ? `${spec.cpu} vCPU` : '',
    memory && long ? `${memory} memory` : memory,
    long && spec.diskMb ? `${memoryWords(spec.diskMb)} disk` : '',
  ]
  return parts.filter(Boolean).join(', ')
}

/** The catalog size a spec matches, if the gateway has a catalog. */
export function sizeName(spec: SandboxSpec, sizes: SandboxSizeOption[]): string | undefined {
  return sizes.find((size) => size.cpu === spec.cpu && size.memoryMb === spec.memoryMb)?.id
}

const TEMPLATE_INCLUDES: Record<string, string> = {
  ubuntu: 'Node.js, Python, Go, Rust, Ruby',
  node: 'npm and yarn, git and curl',
  deno: 'the Deno runtime',
  python: 'Python 3 and pip',
  go: 'the Go toolchain',
  rust: 'cargo and rustc',
}

/** What a template comes with, in our words. */
export function templateIncludes(slug: string | undefined): string {
  return TEMPLATE_INCLUDES[slug?.trim().toLowerCase() ?? ''] ?? ''
}

/**
 * An image as people name it: the template's name when it is one of ours,
 * otherwise the last path segment and tag. Never the registry host.
 */
export function imageWords(
  image: string | undefined,
  templates: Pick<SandboxTemplate, 'image' | 'name' | 'slug'>[] = [],
): { name: string; includes: string } {
  const ref = image?.trim() ?? ''
  if (!ref) return { name: '', includes: '' }
  const template = templates.find((item) => item.image === ref)
  if (template) return { name: template.name, includes: templateIncludes(template.slug) }
  const last = ref.split('/').pop() ?? ref
  const [repo, tag] = last.split('@')[0]!.split(':')
  return { name: tag && tag !== 'latest' ? `${repo} ${tag}` : repo!, includes: '' }
}

export type NetworkRule = 'allow' | 'whitelist' | 'deny' | 'unknown'

export function networkRule(mode: string | undefined): NetworkRule {
  const value = mode?.trim().toLowerCase() ?? ''
  if (value === 'allow' || value === 'whitelist' || value === 'deny') return value
  // Older gateways called "deny" by the Docker network name.
  if (value === 'none') return 'deny'
  return 'unknown'
}

export function sandboxNetworkMode(inst: Pick<SandboxInstance, 'config'>): string | undefined {
  return configText(inst.config, ['networkMode', 'network_mode'])
}

export function networkWords(rule: NetworkRule, hostCount = 0): { title: string; detail: string } {
  switch (rule) {
    case 'allow':
      return { title: 'Full outbound access', detail: 'no host restrictions' }
    case 'deny':
      return { title: 'No outbound access', detail: 'nothing leaves the sandbox' }
    case 'whitelist':
      return {
        title: 'Only chosen hosts',
        detail: hostCount > 0 ? `${hostCount} ${hostCount === 1 ? 'host' : 'hosts'} allowed, everything else is blocked` : 'everything else is blocked',
      }
    default:
      return { title: '', detail: '' }
  }
}

// ─── Time ───────────────────────────────────────────────────────────

function parseTime(value: string | undefined): number | undefined {
  if (!value) return undefined
  const time = new Date(value).getTime()
  // The API sends the zero time for "never".
  return Number.isFinite(time) && time > 86_400_000 ? time : undefined
}

function plural(count: number, unit: string): string {
  return `${count} ${unit}${count === 1 ? '' : 's'}`
}

/** "just now", "14 minutes ago", "3 days ago". Empty when there is no time. */
export function timeAgo(value: string | undefined, now = Date.now()): string {
  const time = parseTime(value)
  if (time === undefined) return ''
  const seconds = Math.max(0, Math.round((now - time) / 1000))
  if (seconds < 45) return 'just now'
  const minutes = Math.round(seconds / 60)
  if (minutes < 60) return `${plural(minutes, 'minute')} ago`
  const hours = Math.round(minutes / 60)
  if (hours < 24) return `${plural(hours, 'hour')} ago`
  const days = Math.round(hours / 24)
  if (days < 60) return `${plural(days, 'day')} ago`
  return `${plural(Math.round(days / 30), 'month')} ago`
}

/** "in 12 minutes", "in 15 hours". Empty when there is no time or it has passed. */
export function timeUntil(value: string | undefined, now = Date.now()): string {
  const time = parseTime(value)
  if (time === undefined || time <= now) return ''
  const minutes = Math.max(1, Math.round((time - now) / 60_000))
  if (minutes < 60) return `in ${plural(minutes, 'minute')}`
  const hours = Math.round(minutes / 60)
  if (hours < 48) return `in ${plural(hours, 'hour')}`
  return `in ${plural(Math.round(hours / 24), 'day')}`
}

/** "4 Jan", with the year when it is not this one. */
export function shortDate(value: string | undefined, now = Date.now()): string {
  const time = parseTime(value)
  if (time === undefined) return ''
  const date = new Date(time)
  const sameYear = date.getFullYear() === new Date(now).getFullYear()
  return date.toLocaleDateString('en-GB', { day: 'numeric', month: 'short', ...(sameYear ? {} : { year: 'numeric' }) })
}

/** The full local date and time, for a tooltip. */
export function exactTime(value: string | undefined): string {
  const time = parseTime(value)
  return time === undefined ? '' : new Date(time).toLocaleString()
}

/** "320 ms", "4.1 s", "41 s", "3 min". */
export function durationWords(ms: number | undefined): string {
  if (ms === undefined || !Number.isFinite(ms) || ms < 0) return ''
  if (ms < 1000) return `${Math.round(ms)} ms`
  const seconds = ms / 1000
  if (seconds < 10) return `${seconds.toFixed(1)} s`
  if (seconds < 90) return `${Math.round(seconds)} s`
  return `${Math.round(seconds / 60)} min`
}

/** 15 → "15 min", 120 → "2 hours", 90 → "90 min". */
export function idleWords(minutes: number): string {
  if (minutes >= 120 && minutes % 60 === 0) return plural(minutes / 60, 'hour')
  return `${minutes} min`
}

// ─── Stopping ───────────────────────────────────────────────────────

type StopFields = Pick<SandboxInstance, 'persistent' | 'keepWarm' | 'agentId' | 'autoStopInterval'>

/** The sandbox belongs to an agent that keeps it between runs. */
export function keptByAgent(inst: StopFields): boolean {
  return !!inst.persistent || !!inst.keepWarm
}

/** Minutes of idleness before it stops, or undefined when it does not or we were not told. */
export function autoStopMinutes(inst: StopFields): number | undefined {
  const minutes = inst.autoStopInterval ?? 0
  return minutes > 0 ? minutes : undefined
}

/**
 * Show the policy, not a countdown. A shell or agent can keep a machine awake.
 */
export function stopsWords(
  inst: SandboxInstance,
  now = Date.now(),
): { text: string; quiet: boolean; title: string } {
  const phase = sandboxPhase(inst)
  if (phaseIsRunning(phase) || phase === 'starting') {
    const minutes = autoStopMinutes(inst)
    if (minutes) return { text: `after ${idleWords(minutes)} idle`, quiet: false, title: '' }
    if (inst.autoStopInterval === 0 && inst.autoStopConfigured) return { text: 'disabled', quiet: true, title: '' }
    if (keptByAgent(inst)) return { text: 'agent policy', quiet: true, title: 'Uses the agent’s idle policy' }
    return { text: '', quiet: false, title: '' }
  }
  if (phaseIsStopped(phase)) {
    const ago = timeAgo(inst.stoppedAt, now)
    const verb = phase === 'sleeping' ? 'went to sleep' : 'stopped'
    return { text: ago ? `${verb} ${ago}` : '', quiet: true, title: exactTime(inst.stoppedAt) }
  }
  if (phase === 'archived') {
    const ago = timeAgo(inst.archivedAt, now)
    return { text: ago ? `archived ${ago}` : '', quiet: true, title: exactTime(inst.archivedAt) }
  }
  return { text: '', quiet: true, title: '' }
}

// ─── Owner ──────────────────────────────────────────────────────────

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

/** A bare UUID. `manual_<uuid>` and `request_<hex>` are not. */
export const isUuid = (value: string | undefined) => UUID.test(value?.trim() ?? '')

export type SandboxOwnerHint =
  | { kind: 'agent'; agentId: string }
  | { kind: 'session'; sessionId: string }
  | { kind: 'none' }

/**
 * Who might own a sandbox, from the row alone. An agent that keeps its
 * sandbox is certain. A session id that is a bare UUID may be an agent run:
 * the caller confirms that with one session lookup and treats any failure as
 * "no owner".
 */
export function ownerHint(inst: Pick<SandboxInstance, 'agentId' | 'sessionId'>): SandboxOwnerHint {
  if (inst.agentId?.trim()) return { kind: 'agent', agentId: inst.agentId.trim() }
  if (isUuid(inst.sessionId)) return { kind: 'session', sessionId: inst.sessionId.trim() }
  return { kind: 'none' }
}

// ─── Schedules ──────────────────────────────────────────────────────

const WEEKDAYS = ['Sundays', 'Mondays', 'Tuesdays', 'Wednesdays', 'Thursdays', 'Fridays', 'Saturdays']
const NUMBER = /^\d+$/

function clock(hour: string, minute: string): string {
  return `${hour.padStart(2, '0')}:${minute.padStart(2, '0')}`
}

/**
 * A cron expression in words, for the common shapes. Returns '' for anything
 * else, and the caller shows the expression alone.
 */
export function scheduleWords(expression: string | undefined): string {
  const expr = expression?.trim() ?? ''
  const named: Record<string, string> = {
    '@hourly': 'Every hour',
    '@daily': 'Daily at 00:00',
    '@midnight': 'Daily at 00:00',
    '@weekly': 'Sundays at 00:00',
    '@monthly': 'Monthly on day 1 at 00:00',
  }
  if (named[expr]) return named[expr]!
  const every = expr.match(/^@every\s+(\d+)([smh])$/)
  if (every) {
    const unit = { s: 'second', m: 'minute', h: 'hour' }[every[2] as 's' | 'm' | 'h']
    return `Every ${plural(Number(every[1]), unit)}`
  }
  const fields = expr.split(/\s+/)
  if (fields.length !== 5) return ''
  const [minute, hour, day, month, weekday] = fields as [string, string, string, string, string]
  if (month !== '*') return ''
  const stepMinutes = minute.match(/^\*\/(\d+)$/)
  if (stepMinutes && hour === '*' && day === '*' && weekday === '*') return `Every ${stepMinutes[1]} min`
  if (minute === '*' && hour === '*' && day === '*' && weekday === '*') return 'Every minute'
  if (!NUMBER.test(minute)) return ''
  const stepHours = hour.match(/^\*\/(\d+)$/)
  if (stepHours && day === '*' && weekday === '*') return `Every ${plural(Number(stepHours[1]), 'hour')}`
  if (hour === '*' && day === '*' && weekday === '*') {
    return minute === '0' ? 'Every hour' : `Every hour at :${minute.padStart(2, '0')}`
  }
  if (!NUMBER.test(hour)) return ''
  const at = clock(hour, minute)
  if (day === '*' && weekday === '*') return `Daily at ${at}`
  if (day === '*' && NUMBER.test(weekday)) return `${WEEKDAYS[Number(weekday) % 7]} at ${at}`
  if (day === '*' && weekday === '1-5') return `Weekdays at ${at}`
  if (NUMBER.test(day) && weekday === '*') return `Monthly on day ${day} at ${at}`
  return ''
}

// ─── Numbers ────────────────────────────────────────────────────────

/** "0 B", "48.2 MB", "3.1 GB". */
export function bytesWords(bytes: number | undefined, binaryLabels = false): string {
  if (!bytes || !Number.isFinite(bytes) || bytes <= 0) return '0 B'
  const units = binaryLabels ? ['B', 'KiB', 'MiB', 'GiB', 'TiB'] : ['B', 'KB', 'MB', 'GB', 'TB']
  const index = Math.min(units.length - 1, Math.floor(Math.log(bytes) / Math.log(1024)))
  const value = bytes / 1024 ** index
  return `${index === 0 || value >= 100 || (binaryLabels && Number.isInteger(value)) ? Math.round(value) : value.toFixed(1)} ${units[index]}`
}

const smallCost = new Intl.NumberFormat('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 4 })

/** Keep short runs visible, without rounding a positive amount down to zero. */
export function costWords(usd: number | undefined): string {
  if (usd === undefined || !Number.isFinite(usd) || usd < 0) return ''
  if (usd > 0 && usd < 0.0001) return '<$0.0001'
  return `$${usd < 1 ? smallCost.format(usd) : usd.toFixed(2)}`
}

/** Read one billing window. The end is pinned before the ledger write completes. */
export function sandboxRunCost(inst: SandboxInstance) {
  const active = phaseIsRunning(sandboxPhase(inst))
  const hasWindow = !!inst.billingStartedAt || active
  if (hasWindow && inst.currentComputeUnavailable) return undefined
  // Protobuf JSON omits a zero in the current window. The optional ledger
  // field preserves zero explicitly, so absence there means unknown.
  const amount = hasWindow
    ? inst.currentComputeCostUsd ?? (inst.billingStartedAt ? 0 : undefined)
    : inst.lastComputeCostUsd
  const value = costWords(amount)
  if (!value) return undefined
  return { value, label: hasWindow && !inst.billingEndedAt ? 'This run' : 'Last run' }
}

/**
 * Everstack invoices this compute: a managed cloud tenant on a list-priced
 * plan. Self-hosted gateways and contract plans see no cost figures.
 */
export function isBilledTier(managedCloud: boolean, tier: string | undefined): boolean {
  const value = tier?.trim().toLowerCase()
  return managedCloud && !!value && value !== 'enterprise'
}

// ─── The list ───────────────────────────────────────────────────────

/** The groups the list's footer counts, and filters by. */
export const LIST_BUCKETS = ['started', 'idle', 'busy', 'sleeping', 'stopped', 'archived', 'error', 'deleted', 'unknown'] as const
export type ListBucket = (typeof LIST_BUCKETS)[number]

export function listBucket(phase: SandboxPhase): ListBucket {
  return phaseIsBusy(phase) ? 'busy' : phase
}

export type ListCounts = Record<ListBucket, number> & {
  /** Everything except deleted sandboxes, which the list hides until asked. */
  total: number
  /** What the busy ones are doing, when they all do the same thing. */
  busyLabel: string
}

export function listCounts(instances: SandboxInstance[]): ListCounts {
  const counts: ListCounts = {
    started: 0, idle: 0, busy: 0, sleeping: 0, stopped: 0, archived: 0,
    error: 0, deleted: 0, unknown: 0, total: 0, busyLabel: 'changing',
  }
  const busy = new Set<SandboxPhase>()
  for (const inst of instances) {
    const phase = sandboxPhase(inst)
    const bucket = listBucket(phase)
    counts[bucket] += 1
    if (bucket !== 'deleted') counts.total += 1
    if (bucket === 'busy') busy.add(phase)
  }
  if (busy.size === 1) counts.busyLabel = phaseLabel([...busy][0]).toLowerCase()
  return counts
}

/**
 * The rows the list shows: deleted sandboxes only when asked for, one group
 * when a footer count is pressed, and whatever the search words match.
 */
export function listRows(
  instances: SandboxInstance[],
  opts: { show?: ListBucket; query?: string; words?: (inst: SandboxInstance) => string } = {},
): SandboxInstance[] {
  const needle = opts.query?.trim().toLowerCase() ?? ''
  return instances.filter((inst) => {
    const phase = sandboxPhase(inst)
    const bucket = listBucket(phase)
    if (opts.show ? bucket !== opts.show : bucket === 'deleted') return false
    if (!needle) return true
    const hay = [inst.name, inst.shortCode, phaseLabel(phase), opts.words?.(inst)].filter(Boolean).join(' ').toLowerCase()
    return needle.split(/\s+/).every((word) => hay.includes(word))
  })
}

/** Newest first, with sandboxes that need attention kept where they were made. */
export function sortNewestFirst(instances: SandboxInstance[]): SandboxInstance[] {
  return [...instances].sort((a, b) => (Date.parse(b.createdAt ?? '') || 0) - (Date.parse(a.createdAt ?? '') || 0))
}
