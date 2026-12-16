// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { buildMap } from './map-model'
import { SummaryStrip } from './hosting-summary'
import { domainsFor, mainApp } from './map-facts'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ to, children }: { to: string; children: ReactNode }) => <a href={to}>{children}</a>,
}))

afterEach(cleanup)
const live = { id: 'first', name: 'App', status: 'Live', worker: false, host: 'web.invalid', databases: [] }
const pending = { ...live, id: 'second', host: 'other.invalid', domain: 'new.invalid', verified: false }
const main = { ...live, domain: 'primary.invalid', verified: true }
const map = { ...buildMap([], [], []), apps: [main, pending] }
const data = {
  access: { deploy: true }, map, appsEnabled: true, problems: [],
  catalog: { services: [], limit: 2, storage_gib: 1, can_delete: true, can_link: true, can_provision: true },
  issues: { count: 3, truncated: false }, total: 2, sites: undefined, running: 2,
  issuesPending: false, sitesPending: false, databasesPending: false, appsPending: false,
}
const labels = () => Array.from(document.querySelectorAll('dt'), (item) => item.textContent)

it('prefers a verified live domain and counts distinct records still waiting for DNS', () => {
  const worker = { ...live, worker: true, domain: 'ignore.invalid' }
  expect(mainApp([worker, { ...live, status: 'Stopped' }, main])).toBe(main)
  expect(domainsFor([worker, pending, main, pending])).toMatchObject({
    target: pending, host: main.domain, waiting: 1, detail: '1 more waiting for DNS',
  })
  expect(domainsFor([live, live])).toMatchObject({ host: live.host, detail: '1 in total' })
  expect(domainsFor([worker])).toMatchObject({ host: undefined, detail: undefined })
})

it('does not invent speed, failures or traffic when only inventory is available', () => {
  render(<SummaryStrip data={data} />)
  expect(labels()).toEqual(['Apps', 'Databases', 'Issues', 'Domains'])
  expect(screen.getByText('3')).toBeTruthy()
  expect(screen.getByText('primary.invalid')).toBeTruthy()
  expect(screen.getByText('1 more waiting for DNS')).toBeTruthy()
  expect(screen.queryByText(/requests/)).toBeNull()
  expect(document.querySelector('svg')).toBeNull()
})

it('keeps totals visibly partial and hides unresolved domain totals', () => {
  const issues = { count: 41, truncated: true }
  const { rerender } = render(<SummaryStrip data={{ ...data, total: 50, issues }} />)
  expect(labels()).toEqual(['Apps shown', 'Databases', 'Issues', 'Domains shown'])
  expect(screen.getByText('41+')).toBeTruthy()
  rerender(<SummaryStrip data={{ ...data, appsPending: true, issuesPending: true, issues: undefined }} />)
  expect(screen.getAllByText('Loading')).toHaveLength(3)
  expect(screen.queryByText('primary.invalid')).toBeNull()
})

it('renders only explicitly provided measurements including zero values', () => {
  const traffic = { requestsPerMinute: 0, history: [3, 4, 0], failurePercent: 0 }
  render(<SummaryStrip data={data} traffic={traffic} speedMs={32} />)
  expect(labels()).toEqual(['Traffic', 'Speed', 'Issues', 'Domains'])
  expect(screen.getByText('32 ms')).toBeTruthy()
  expect(screen.getByText('0% of requests fail')).toBeTruthy()
  expect(document.querySelector('polyline')?.getAttribute('points')).toContain('100.00,100.00')
})
