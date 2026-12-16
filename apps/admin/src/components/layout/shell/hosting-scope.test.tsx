// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen } from '@testing-library/react'
import { useMemo, useState } from 'react'
import { afterEach, expect, it, vi } from 'vitest'
import { setActiveOrgId } from '@/lib/active-org'
import { HostingScope, useHostingInfo, usePublishHosting } from './hosting-scope'

const session = vi.hoisted(() => ({ org: 'first', instance: 'https://first.example.test' }))
vi.mock('@/hooks/auth/use-auth', () => ({
  useSession: () => ({ data: { user: { organizations: [{ id: session.org }] } } }),
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => session.instance }))

function Label() {
  return <span>{useHostingInfo()?.name}</span>
}

function Detail() {
  const [name, setName] = useState('')
  const info = useMemo(() => ({ name, databases: false, stores: [], sites: false,
    deployments: [], jobs: [], domains: [], variables: [] }), [name])
  usePublishHosting(info)
  return <input value={name} onChange={(event) => setName(event.target.value)} />
}

afterEach(() => { cleanup(); setActiveOrgId(null) })

it('discards form state and all navigation labels before showing a different org or instance', () => {
  setActiveOrgId(session.org)
  const tree = () => <HostingScope><Label /><Detail /></HostingScope>
  const { rerender } = render(tree())
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'Private A' } })
  expect(screen.getByText('Private A')).toBeTruthy()

  session.org = 'second'
  rerender(tree())
  expect(screen.queryByText('Private A')).toBeNull()
  expect(screen.queryByRole('textbox')).toBeNull()
  act(() => setActiveOrgId(session.org))
  expect(screen.getByDisplayValue('')).toBeTruthy()
  fireEvent.change(screen.getByRole('textbox'), { target: { value: 'Private B' } })
  session.instance = 'https://second.example.test'
  rerender(tree())
  expect(screen.queryByText('Private B')).toBeNull()
  expect(screen.getByDisplayValue('')).toBeTruthy()
})
