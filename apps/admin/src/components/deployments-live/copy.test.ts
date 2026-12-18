import { describe, expect, it } from 'vitest'
import type { DeploymentCard, DeploymentKind, DeploymentRule, DeploymentsOverview, DeploymentsRange } from '@/server/hosting-deployments'
import { changedTitle, chip, COPY_BUDGET, grouped, links, number, quietNote, quietOrder, sentence, subline, summary, target, when, where } from './copy'

const now = new Date('2026-12-18T14:20:00')
const at = (h: number, m = 0, day = 18) => new Date(2026, 11, day, h, m).toISOString()

function card(over: Partial<DeploymentCard> & { kind?: DeploymentKind } = {}): DeploymentCard {
  const { kind = 'app', ...rest } = over
  return {
    group: 'quiet',
    thing: { kind, id: 'box-1', name: 'Storefront', project: { id: 'p1', slug: 'shop', name: 'shop' }, environment: 'Production' },
    ...rest,
  }
}

const failing = card({
  group: 'needs_you', rule: 'failing', new: true, release: { id: 'r10', at: at(13, 38) },
  since_release: { requests: 2140, failed: 38 }, last_hour: { requests: 1800, failed: 30 }, at: at(13, 38),
})

describe('card copy', () => {
  it('says where a thing lives', () => {
    expect(where(failing)).toBe('App in shop')
    expect(where(card({ kind: 'sandbox', thing: { kind: 'sandbox', id: 's', name: 'fair-hawk' } }))).toBe('Sandbox, not in a project')
    expect(where(card({ kind: 'worker', thing: { kind: 'worker', id: 'w', name: 'receipts-worker', project: { id: 'p', slug: 'shop', name: 'shop' }, environment: 'receipts-pdf', preview: true } })))
      .toBe('Worker in shop, receipts-pdf')
  })

  it('names times plainly', () => {
    expect(when(at(13, 38), now)).toBe('13:38')
    expect(when(at(18, 40, 17), now)).toBe('yesterday at 18:40')
    expect(when(at(9, 0, 12), now)).toBe('12 Dec at 09:00')
  })

  it('writes the failing release card', () => {
    expect(number(failing, now)).toBe('38 failed requests since 13:38')
    const yesterday = { ...failing, release: { id: 'r', at: at(18, 40, 17) } }
    expect(number(yesterday, now)).toBe('38 failed requests since yesterday 18:40')
    const many = { ...yesterday, since_release: { requests: 9e8, failed: 123_456_789 } }
    expect(number(many, now)).toBe('123.5M failed requests since yesterday')
    expect(sentence(failing, now)).toBe('38 of 2,140 requests failed since the release at 13:38. In the last hour 30 of 1,800 failed.')
    expect(chip(failing)).toEqual({ label: 'Failing', tone: 'bad' })
    expect(links(failing).map((l) => l.label)).toEqual(['Logs', 'The release'])
  })

  it('gives quiet cards no chip and the number only', () => {
    const quiet = card({ last_hour: { requests: 1320, failed: 0 } })
    expect(chip(quiet)).toBeUndefined()
    expect(number(quiet, now)).toBe('22 requests a minute, no errors')
    expect(number(card({ kind: 'bucket', bytes: 1_181_116_006, objects: 2814 }), now)).toBe('1.1 GB in 2,814 files')
    expect(number(card({ kind: 'sandbox', asleep: true }), now)).toBe('Asleep')
  })

  it('writes the failed release card', () => {
    const failed = card({ kind: 'worker', group: 'needs_you', rule: 'release_failed', release: { id: 'r4', at: at(13, 45) }, at: at(13, 45) })
    expect(chip(failed)).toEqual({ label: 'Release failed', tone: 'bad' })
    expect(number(failed, now)).toBe('Started 13:45, never went live')
    expect(number({ ...failed, release: { id: 'r4', at: at(18, 40, 17) } }, now)).toBe('Started yesterday 18:40, never went live')
    expect(sentence(failed, now)).toBe('It stopped before it was served, so nothing switched over.')
  })

  it('keeps every number, sentence and link inside the copy budget', () => {
    const rules: DeploymentRule[] = ['failing', 'release_failed', 'shipped', 'variable_changed', 'added', 'linked', 'unlinked', 'published', 'created', '']
    const kinds: DeploymentKind[] = ['app', 'worker', 'sandbox', 'postgres', 'redis', 'site', 'bucket']
    const huge = { requests: 987_654_321, failed: 123_456_789 }
    for (const kind of kinds) {
      for (const rule of rules) {
        for (const group of ['needs_you', 'changed'] as const) {
          const c = card({
            kind, group, rule, at: at(9, 5, 3), actor: 'Alexandra Montgomery-Smith', variable: 'STRIPE_WEBHOOK_SECRET_KEY',
            release: { id: 'r', at: at(9, 5, 3) }, since_release: huge, last_hour: huge, day: huge,
            bytes: 9_876_543_210_123, objects: 987_654_321, files: 98_765, status: 'running',
            thing: { kind, id: 'x', name: 'a-very-long-service-name-01', project: { id: 'p', slug: 'p', name: 'customer-portal' }, environment: 'Production' },
          })
          const figure = number(c, now)
          expect(figure.length, `${kind}/${rule} number: ${figure}`).toBeLessThanOrEqual(COPY_BUDGET.number)
          const say = sentence(c, now)
          const budget = group === 'needs_you' ? COPY_BUDGET.needs : COPY_BUDGET.changed
          expect(say.length, `${kind}/${rule}/${group}: ${say}`).toBeLessThanOrEqual(budget)
          expect(links(c).length).toBeLessThanOrEqual(2)
          for (const text of [figure, say, where(c), chip(c)?.label ?? '']) {
            expect(text).not.toMatch(/\u2014|Hosting|Mid[\s_-]*Fusion/i)
          }
        }
      }
    }
  })
})

describe('grouping and summary', () => {
  const shipped = card({ group: 'changed', rule: 'shipped', actor: 'Jonas', at: at(11, 5), thing: { kind: 'app', id: 'h', name: 'help-center' } })
  const published = card({ group: 'changed', rule: 'published', at: at(12, 50), thing: { kind: 'site', id: 's', name: 'docs' } })
  const quiet = card({ thing: { kind: 'postgres', id: 'd', name: 'orders' } })

  it('keeps the server order inside each group', () => {
    const g = grouped([quiet, shipped, failing, published])
    expect(g.needs).toEqual([failing])
    expect(g.changed).toEqual([shipped, published])
    expect(g.quiet).toEqual([quiet])
  })

  it('leads with what needs you', () => {
    expect(summary(grouped([failing, shipped]))).toEqual({
      lead: '1 thing needs you.', rest: 'Storefront has failed 38 requests since its last release.',
    })
  })

  it('words both R1 cases in the summary while they sit under Changed in shadow', () => {
    const shadowFailing = { ...failing, group: 'changed' as const, new: undefined }
    const shadowFailed = card({ group: 'changed', rule: 'release_failed', release: { id: 'r11', at: at(13, 50) }, at: at(13, 50), thing: { kind: 'app', id: 'd', name: 'desk' } })
    expect(summary(grouped([shipped, shadowFailing])).rest)
      .toBe('Storefront has failed 38 requests since its last release and Jonas shipped help-center; everything else ran as usual.')
    expect(summary(grouped([shadowFailed])).rest).toBe('A release of desk failed; everything else ran as usual.')
    for (const text of [summary(grouped([shadowFailing, shadowFailed, shipped])).rest, summary(grouped([shadowFailed, published])).rest]) {
      expect(text).not.toContain('was created')
      expect(text).not.toContain('Nothing needs you')
    }
    // Live, both cases lead the summary under Needs you.
    expect(summary(grouped([failing, { ...shadowFailed, group: 'needs_you' }])).rest)
      .toBe('Storefront has failed 38 requests since its last release and a release of desk failed.')
  })

  it('says a calm day in one line', () => {
    expect(summary(grouped([shipped, published, quiet])).rest)
      .toBe('Nothing needs you. Jonas shipped help-center and docs was published; everything else ran as usual.')
    expect(summary(grouped([quiet])).rest).toBe('Nothing needs you, and nothing changed.')
  })

  it('says only the state of a private app the caller may not open', () => {
    const restricted = card({ restricted: true, status: 'running', thing: { kind: 'app', id: 'pa', name: 'quiet-app' } })
    expect(number(restricted, now)).toBe('Running')
    expect(number({ ...restricted, asleep: true, status: 'stopped' }, now)).toBe('Asleep')
    expect(target(restricted)).toBe('/deployments/sandboxes')
    expect(number({ ...restricted, restricted: undefined }, now)).toBe('No requests today')
  })

  it('opens each kind on its own page, never the page the card is on', () => {
    expect(target(card({ kind: 'function', thing: { kind: 'function', id: 'f', name: 'resize' } }))).toBe('/deployments/functions')
  })

  it('counts since the last visit, or the last day on a first visit', () => {
    const groups = grouped([shipped, published, quiet])
    expect(subline({ now: now.toISOString(), since: at(18, 40, 17), last_visit: at(18, 40, 17), cards: [] }, groups, now))
      .toBe('2 changed since your last visit, yesterday at 18:40. 1 running quietly.')
    expect(subline({ now: now.toISOString(), since: at(14, 20, 17), last_visit: null, cards: [] }, groups, now))
      .toBe('2 changed in the last 24 hours. 1 running quietly.')
  })
})

describe('the time range', () => {
  const overview = (over: Partial<DeploymentsOverview> = {}): DeploymentsOverview =>
    ({ now: now.toISOString(), since: at(14, 20, 17), cards: [], ...over })

  it('names the range in every request count', () => {
    const day = (requests: number, failed: number) => card({ day: { requests, failed } })
    expect(number(day(40, 0), now)).toBe('40 requests today, no errors')
    expect(number(day(40, 0), now, '24h')).toBe('40 requests today, no errors')
    expect(number(day(40, 2), now, '6h')).toBe('40 requests in 6 hours, 2 errors')
    expect(number(day(2140, 0), now, '7d')).toBe('2,140 requests in 7 days, no errors')
    expect(number(card(), now, '6h')).toBe('No requests in 6 hours')
    expect(number(card(), now, '7d')).toBe('No requests in 7 days')
    // The last hour is a rate: the range never changes it.
    expect(number(card({ last_hour: { requests: 1320, failed: 0 }, day: { requests: 9, failed: 0 } }), now, '7d'))
      .toBe('22 requests a minute, no errors')
  })

  it('keeps every range inside the number budget', () => {
    for (const range of ['6h', '24h', '7d'] as DeploymentsRange[]) {
      for (const [requests, failed] of [[99_999, 99_999], [99_999, 0], [987_654_321, 123_456_789], [1, 1]]) {
        const figure = number(card({ day: { requests, failed } }), now, range)
        expect(figure.length, `${range}: ${figure}`).toBeLessThanOrEqual(COPY_BUDGET.number)
      }
    }
    expect(number(card({ day: { requests: 99_999, failed: 99_999 } }), now, '6h')).toBe('99,999 requests in 6 hours, with errors')
  })

  it('titles Changed by the last visit, or on a first visit by the range', () => {
    expect(changedTitle(overview({ last_visit: at(18, 40, 17) }))).toBe('Changed since your last visit')
    expect(changedTitle(overview())).toBe('Changed in the last 24 hours')
    expect(changedTitle(overview({ window: '6h' }))).toBe('Changed in the last 6 hours')
    expect(changedTitle(overview({ window: '7d' }))).toBe('Changed in the last 7 days')
    const groups = grouped([card({ group: 'changed', rule: 'created' }), card()])
    expect(subline(overview({ window: '7d' }), groups, now)).toBe('1 changed in the last 7 days. 1 running quietly.')
  })

  it('says "No changes in" the range only when that is true', () => {
    expect(quietNote(overview(), now)).toBe('No changes in 24 hours.')
    expect(quietNote(overview({ window: '6h' }), now)).toBe('No changes in 6 hours.')
    // A last visit inside the range: quiet things may have changed before it.
    expect(quietNote(overview({ last_visit: at(18, 40, 17) }), now)).toBe('No changes since your last visit.')
    expect(quietNote(overview({ last_visit: at(18, 40, 17), window: '6h' }), now)).toBe('No changes in 6 hours.')
    expect(quietNote(overview({ last_visit: at(18, 40, 17), window: '7d' }), now)).toBe('No changes since your last visit.')
    expect(quietNote(overview({ last_visit: at(9, 0, 1), window: '7d' }), now)).toBe('No changes in 7 days.')
  })

  it('lists sleeping things last, keeping the order of each part', () => {
    const named = (name: string, asleep?: boolean) => card({ asleep, thing: { kind: 'sandbox', id: name, name } })
    const order = quietOrder([named('a', true), named('b'), named('c', true), named('d')]).map((c) => c.thing.name)
    expect(order).toEqual(['b', 'd', 'a', 'c'])
  })
})
