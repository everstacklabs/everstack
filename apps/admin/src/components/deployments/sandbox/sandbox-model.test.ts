import { describe, expect, it } from 'vitest'
import type { SandboxInstance } from '@/server/sandbox'
import {
  autoStopMinutes,
  bytesWords,
  costWords,
  durationWords,
  errorSentence,
  idleWords,
  imageWords,
  isBilledTier,
  isUuid,
  listCounts,
  listRows,
  memoryWords,
  networkRule,
  networkWords,
  ownerHint,
  phaseLabel,
  sandboxPhase,
  sandboxRunCost,
  sandboxSpec,
  sandboxTitle,
  scheduleWords,
  sizeName,
  specWords,
  stopsWords,
  timeAgo,
  timeUntil,
} from './sandbox-model'

const row = (over: Partial<SandboxInstance>): SandboxInstance => ({
  id: 'sbx_1',
  sessionId: 'manual_1',
  tenantId: '',
  backend: 'docker',
  containerId: '',
  image: '',
  status: 'running',
  createdAt: '',
  expiresAt: '',
  ...over,
})

const NOW = Date.parse('2026-12-05T12:00:00Z')

describe('sandboxPhase', () => {
  it('maps the internal lifecycle vocabulary', () => {
    expect(sandboxPhase(row({ lifecycleState: 'running' }))).toBe('started')
    expect(sandboxPhase(row({ lifecycleState: 'sleeping' }))).toBe('sleeping')
    expect(sandboxPhase(row({ lifecycleState: 'reviving' }))).toBe('starting')
    expect(sandboxPhase(row({ lifecycleState: 'terminated' }))).toBe('deleted')
    expect(sandboxPhase(row({ lifecycleState: 'failed' }))).toBe('error')
  })

  it('falls back to the public label, then to the legacy status', () => {
    expect(sandboxPhase(row({ status: 'unknown', state: 'archived' }))).toBe('archived')
    expect(sandboxPhase(row({ status: 'running' }))).toBe('started')
    expect(sandboxPhase(row({ status: 'something-new' }))).toBe('unknown')
  })

  it('prefers observations, preserving legacy sleep hints only for completed stops', () => {
    expect(sandboxPhase(row({ runtimeState: 'sleeping', state: 'stopped', lifecycleState: 'stopped' }))).toBe('sleeping')
    expect(sandboxPhase(row({ runtimeState: 'stopped', desiredState: 'sleeping' }))).toBe('stopped')
    expect(sandboxPhase(row({ lifecycleState: 'stopped', desiredState: 'sleeping' }))).toBe('sleeping')
    expect(sandboxPhase(row({ lifecycleState: 'stopping', desiredState: 'sleeping' }))).toBe('stopping')
    expect(sandboxPhase(row({ status: 'SANDBOX_STATUS_IDLE' }))).toBe('idle')
    expect(sandboxPhase(row({ lifecycleState: 'running', status: 'idle' }))).toBe('idle')
    expect(sandboxPhase(row({ status: 'unspecified', desiredState: 'sleeping' }))).toBe('unknown')
    expect(sandboxPhase(row({ status: 'toString' }))).toBe('unknown')
  })

  it('labels every phase in plain words', () => {
    expect(phaseLabel('started')).toBe('Started')
    expect(phaseLabel('deleted')).toBe('Deleted')
  })
})

describe('names and errors', () => {
  it('never falls back to an id', () => {
    expect(sandboxTitle({ name: ' calm-fox ', shortCode: 'k7m2x9qa' })).toBe('calm-fox')
    expect(sandboxTitle({ name: '', shortCode: 'k7m2x9qa' })).toBe('k7m2x9qa')
    expect(sandboxTitle({ name: '', shortCode: '' })).toBe('This sandbox')
    expect(sandboxTitle(undefined)).toBe('This sandbox')
  })

  it('words known error reasons and stays general for the rest', () => {
    expect(errorSentence('vm_not_found')).toBe('Its machine went away.')
    expect(errorSentence('brand_new_reason')).toBe('Something went wrong while it was running.')
    expect(errorSentence(undefined)).toBe('Something went wrong while it was running.')
  })
})

describe('size', () => {
  it('reads either key spelling and ignores zeros', () => {
    expect(sandboxSpec({ config: { cpu_limit: 1, memory_mb: '1024', disk_mb: 0 } })).toEqual({
      cpu: 1,
      memoryMb: 1024,
      diskMb: undefined,
    })
    expect(sandboxSpec({ config: { cpuLimit: 0.5, memoryMb: 512 } }).cpu).toBe(0.5)
  })

  it('words memory and the whole spec', () => {
    expect(memoryWords(512)).toBe('512 MB')
    expect(memoryWords(1024)).toBe('1 GB')
    expect(memoryWords(1536)).toBe('1.5 GB')
    expect(specWords({ cpu: 1, memoryMb: 1024, diskMb: 20480 })).toBe('1 vCPU, 1 GB')
    expect(specWords({ cpu: 1, memoryMb: 1024, diskMb: 20480 }, true)).toBe('1 vCPU, 1 GB memory, 20 GB disk')
    expect(specWords({})).toBe('')
  })

  it('names a size only when the catalog has it', () => {
    const sizes = [{ id: 'small', cpu: 1, memoryMb: 1024, diskMb: 20480 }]
    expect(sizeName({ cpu: 1, memoryMb: 1024 }, sizes)).toBe('small')
    expect(sizeName({ cpu: 3, memoryMb: 1024 }, sizes)).toBeUndefined()
    expect(sizeName({ cpu: 1, memoryMb: 1024 }, [])).toBeUndefined()
  })
})

describe('imageWords', () => {
  const templates = [{ image: 'ghcr.io/everstacklabs/sandbox:fullstack', name: 'Ubuntu', slug: 'ubuntu' }]

  it('uses the template name for our images', () => {
    expect(imageWords('ghcr.io/everstacklabs/sandbox:fullstack', templates)).toEqual({
      name: 'Ubuntu',
      includes: 'Node.js, Python, Go, Rust, Ruby',
    })
  })

  it('drops the registry host for anything else', () => {
    expect(imageWords('ghcr.io/acme/tools/runner:v2').name).toBe('runner v2')
    expect(imageWords('python:latest').name).toBe('python')
    expect(imageWords('registry.local:5000/base@sha256:abc').name).toBe('base')
    expect(imageWords(undefined).name).toBe('')
  })
})

describe('network', () => {
  it('treats empty and unknown modes as unknown, never as open', () => {
    expect(networkRule('')).toBe('unknown')
    expect(networkRule(undefined)).toBe('unknown')
    expect(networkRule('bridge')).toBe('unknown')
    expect(networkRule('none')).toBe('deny')
    expect(networkRule('Allow')).toBe('allow')
  })

  it('says each rule in a sentence', () => {
    expect(networkWords('allow').title).toBe('Full outbound access')
    expect(networkWords('deny').title).toBe('No outbound access')
    expect(networkWords('whitelist', 1).detail).toBe('1 host allowed, everything else is blocked')
    expect(networkWords('unknown').title).toBe('')
  })
})

describe('time', () => {
  it('says how long ago', () => {
    expect(timeAgo('2026-12-05T11:59:50Z', NOW)).toBe('just now')
    expect(timeAgo('2026-12-05T11:46:00Z', NOW)).toBe('14 minutes ago')
    expect(timeAgo('2026-12-05T11:00:00Z', NOW)).toBe('1 hour ago')
    expect(timeAgo('2026-12-02T12:00:00Z', NOW)).toBe('3 days ago')
  })

  it('is empty for a missing or zero time', () => {
    expect(timeAgo(undefined, NOW)).toBe('')
    expect(timeAgo('0001-01-01T00:00:00Z', NOW)).toBe('')
    expect(timeAgo('not a date', NOW)).toBe('')
  })

  it('says how long until, and nothing once passed', () => {
    expect(timeUntil('2026-12-05T12:12:00Z', NOW)).toBe('in 12 minutes')
    expect(timeUntil('2026-12-06T03:00:00Z', NOW)).toBe('in 15 hours')
    expect(timeUntil('2026-12-05T11:00:00Z', NOW)).toBe('')
  })

  it('words durations and idle minutes', () => {
    expect(durationWords(320)).toBe('320 ms')
    expect(durationWords(4100)).toBe('4.1 s')
    expect(durationWords(41_000)).toBe('41 s')
    expect(durationWords(undefined)).toBe('')
    expect(idleWords(15)).toBe('15 min')
    expect(idleWords(120)).toBe('2 hours')
    expect(idleWords(90)).toBe('90 min')
  })
})

describe('stopsWords', () => {
  it('states the rule for a started sandbox, never a countdown', () => {
    const words = stopsWords(row({ lifecycleState: 'running', autoStopInterval: 15 }), NOW)
    expect(words).toEqual({ text: 'after 15 min idle', quiet: false, title: '' })
  })

  it('says nothing when the interval is unknown', () => {
    expect(stopsWords(row({ lifecycleState: 'running' }), NOW).text).toBe('')
    expect(stopsWords(row({ lifecycleState: 'running', autoStopInterval: 0 }), NOW).text).toBe('')
    expect(autoStopMinutes(row({ autoStopInterval: 0 }))).toBeUndefined()
  })

  it('honors the saved interval for persistent agents, including explicit zero', () => {
    const words = stopsWords(row({ lifecycleState: 'running', persistent: true, autoStopInterval: 15 }), NOW)
    expect(words.text).toBe('after 15 min idle')
    expect(autoStopMinutes(row({ keepWarm: true, autoStopInterval: 15 }))).toBe(15)
    expect(stopsWords(row({ persistent: true, autoStopInterval: 0, autoStopConfigured: true })).text).toBe('disabled')
    expect(stopsWords(row({ persistent: true })).text).toBe('agent policy')
  })

  it('uses the stop and archive times only when the row has them', () => {
    expect(stopsWords(row({ lifecycleState: 'sleeping', stoppedAt: '2026-12-02T12:00:00Z' }), NOW).text).toBe(
      'went to sleep 3 days ago',
    )
    expect(stopsWords(row({ lifecycleState: 'sleeping' }), NOW).text).toBe('')
    expect(stopsWords(row({ lifecycleState: 'archived', archivedAt: '2026-11-23T12:00:00Z' }), NOW).text).toBe(
      'archived 12 days ago',
    )
    expect(stopsWords(row({ lifecycleState: 'error' }), NOW).text).toBe('')
  })
})

describe('ownerHint', () => {
  it('trusts an agent id', () => {
    expect(ownerHint({ agentId: 'agt_1', sessionId: 'trp-agt_1' })).toEqual({ kind: 'agent', agentId: 'agt_1' })
  })

  it('only looks up a session id that is a bare UUID', () => {
    const uuid = '9f1d979b-2d70-4d28-92aa-bcf0bbbc5b76'
    expect(ownerHint({ sessionId: uuid })).toEqual({ kind: 'session', sessionId: uuid })
    expect(ownerHint({ sessionId: `manual_${uuid}` })).toEqual({ kind: 'none' })
    expect(ownerHint({ sessionId: 'request_0123456789abcdef0123456789abcdef' })).toEqual({ kind: 'none' })
    expect(ownerHint({ sessionId: 'trp-agent' })).toEqual({ kind: 'none' })
    expect(isUuid(` ${uuid} `)).toBe(true)
    expect(isUuid(`${uuid}-extra`)).toBe(false)
  })
})

describe('scheduleWords', () => {
  it('reads the common shapes', () => {
    expect(scheduleWords('0 2 * * *')).toBe('Daily at 02:00')
    expect(scheduleWords('*/30 * * * *')).toBe('Every 30 min')
    expect(scheduleWords('0 * * * *')).toBe('Every hour')
    expect(scheduleWords('15 * * * *')).toBe('Every hour at :15')
    expect(scheduleWords('0 */6 * * *')).toBe('Every 6 hours')
    expect(scheduleWords('30 9 * * 1')).toBe('Mondays at 09:30')
    expect(scheduleWords('0 9 * * 1-5')).toBe('Weekdays at 09:00')
    expect(scheduleWords('0 0 1 * *')).toBe('Monthly on day 1 at 00:00')
    expect(scheduleWords('@hourly')).toBe('Every hour')
    expect(scheduleWords('@every 5m')).toBe('Every 5 minutes')
  })

  it('gives up on shapes it cannot say exactly', () => {
    expect(scheduleWords('0 2 * 6 *')).toBe('')
    expect(scheduleWords('0,30 2 * * *')).toBe('')
    expect(scheduleWords('0 2 1 * 1')).toBe('')
    expect(scheduleWords('nonsense')).toBe('')
    expect(scheduleWords(undefined)).toBe('')
  })
})

describe('numbers', () => {
  it('words byte counts', () => {
    expect(bytesWords(0)).toBe('0 B')
    expect(bytesWords(undefined)).toBe('0 B')
    expect(bytesWords(512)).toBe('512 B')
    expect(bytesWords(48.2 * 1024 * 1024)).toBe('48.2 MB')
  })

  it('distinguishes free, sub-cent, and unknown compute', () => {
    expect(costWords(0.06)).toBe('$0.06')
    expect(costWords(0.015604935)).toBe('$0.0156')
    expect(costWords(0.073757835)).toBe('$0.0738')
    expect(costWords(0.00777666)).toBe('$0.0078')
    expect(costWords(0.000333)).toBe('$0.0003')
    expect(costWords(0.000002)).toBe('<$0.0001')
    expect(costWords(1.512)).toBe('$1.51')
    expect(costWords(0)).toBe('$0.00')
    expect(costWords(undefined)).toBe('')
    expect(costWords(-1)).toBe('')
    expect(costWords(NaN)).toBe('')
    expect(costWords(Infinity)).toBe('')
  })

  it.each(['sleeping', 'stopped', 'archived', 'deleted', 'failed'])('shows only the settled cost while %s', runtimeState => {
    const closed = row({ runtimeState, currentComputeCostUsd: 9, lastComputeCostUsd: 0.00777666 })
    expect(sandboxRunCost(closed)).toEqual({ label: 'Last run', value: '$0.0078' })
    expect(sandboxRunCost({ ...closed, lastComputeCostUsd: 0 })).toEqual({ label: 'Last run', value: '$0.00' })
    expect(sandboxRunCost({ ...closed, lastComputeCostUsd: undefined })).toBeUndefined()
  })

  it.each(['running', 'idle'])('never reuses the previous run while %s', runtimeState => {
    const active = row({ runtimeState, lastComputeCostUsd: 9 })
    expect(sandboxRunCost(active)).toBeUndefined()
    expect(sandboxRunCost({ ...active, currentComputeCostUsd: 0.0156 })).toEqual({ label: 'This run', value: '$0.0156' })
    expect(sandboxRunCost({ ...active, billingStartedAt: '2026-12-01T00:00:00Z' })).toEqual({ label: 'This run', value: '$0.00' })
  })

  it('reports exactly one window during a stop and a pending ledger close', () => {
    const stopping = row({ runtimeState: 'stopping', billingStartedAt: '2026-12-01T00:00:00Z', currentComputeCostUsd: 0.025, lastComputeCostUsd: 4 })
    expect(sandboxRunCost(stopping)).toEqual({ label: 'This run', value: '$0.025' })
    expect(sandboxRunCost({ ...stopping, billingEndedAt: '2026-12-01T00:05:00Z' })).toEqual({ label: 'Last run', value: '$0.025' })
    expect(sandboxRunCost({ ...stopping, currentComputeUnavailable: true })).toBeUndefined()
  })

  it('bills managed list-priced plans only', () => {
    expect(isBilledTier(true, 'pro')).toBe(true)
    expect(isBilledTier(true, 'Enterprise')).toBe(false)
    expect(isBilledTier(true, undefined)).toBe(false)
    expect(isBilledTier(false, 'pro')).toBe(false)
  })
})

describe('the list', () => {
  const rows = [
    row({ id: 'a', name: 'calm-fox', shortCode: 'k7m2x9qa', lifecycleState: 'running' }),
    row({ id: 'b', name: 'bold-lynx', lifecycleState: 'creating' }),
    row({ id: 'c', name: 'keen-owl', lifecycleState: 'error' }),
    row({ id: 'd', name: 'warm-koi', lifecycleState: 'stopped' }),
    row({ id: 'e', name: 'sly-otter', lifecycleState: 'archived' }),
    row({ id: 'f', name: 'old-newt', lifecycleState: 'deleted' }),
  ]

  it('counts each group and leaves deleted sandboxes out of the total', () => {
    const counts = listCounts(rows)
    expect(counts).toMatchObject({ started: 1, busy: 1, error: 1, stopped: 1, archived: 1, deleted: 1, total: 5 })
    expect(counts.busyLabel).toBe('starting')
  })

  it('names mixed busy work plainly', () => {
    expect(listCounts([...rows, row({ id: 'g', lifecycleState: 'stopping' })]).busyLabel).toBe('changing')
  })

  it('hides deleted sandboxes until they are asked for', () => {
    expect(listRows(rows).map((r) => r.id)).toEqual(['a', 'b', 'c', 'd', 'e'])
    expect(listRows(rows, { show: 'deleted' }).map((r) => r.id)).toEqual(['f'])
    expect(listRows(rows, { show: 'stopped' }).map((r) => r.id)).toEqual(['d'])
    expect(listRows(rows, { show: 'archived' }).map((r) => r.id)).toEqual(['e'])
  })

  it('searches the name, the short code and the words a caller adds', () => {
    expect(listRows(rows, { query: 'K7M2' }).map((r) => r.id)).toEqual(['a'])
    expect(listRows(rows, { query: 'owl' }).map((r) => r.id)).toEqual(['c'])
    expect(listRows(rows, { query: 'python', words: (r) => (r.id === 'd' ? 'Python' : '') }).map((r) => r.id)).toEqual(['d'])
    expect(listRows(rows, { query: 'nothing-like-this' })).toEqual([])
  })
})
