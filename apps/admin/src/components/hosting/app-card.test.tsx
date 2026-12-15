// @vitest-environment jsdom
import { act, cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'
import { AppCard } from './app-card'
import { type AppNode } from './map-model'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ children }: { children: ReactNode }) => <a href="/internal">{children}</a>,
}))

const app: AppNode = {
  id: 'example', name: '<img src=x>', status: 'Live', worker: false,
  framework: 'Next.js', host: 'app.example.test', preview: 'https://app.example.test/',
  databases: [{ id: 'db', name: 'ledger', kind: 'postgres', status: 'ready', linked_apps: ['example'] }],
}

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

it('mounts an inert, isolated frame only while visible and keeps it outside the link', () => {
  let visible: (value: boolean) => void
  const disconnect = vi.fn()
  vi.stubGlobal('IntersectionObserver', class {
    constructor(update: IntersectionObserverCallback) {
      visible = (value) => update([{
        isIntersecting: value, intersectionRatio: value ? 1 : 0,
      } as IntersectionObserverEntry], this as unknown as IntersectionObserver)
    }
    observe() {}
    disconnect = disconnect
  })
  const { container, unmount } = render(<AppCard app={app} />)
  expect(container.querySelector('iframe, img')).toBeNull()
  expect(screen.getByText('<img src=x>')).toBeTruthy()
  expect(screen.getByText('Uses ledger')).toBeTruthy()
  act(() => visible(true))
  const frame = screen.getByTitle('Application preview')
  expect(frame.getAttribute('sandbox')).toBe('allow-scripts')
  expect(frame.getAttribute('src')).toBe(app.preview)
  expect(frame.getAttribute('referrerpolicy')).toBe('no-referrer')
  expect(frame.getAttribute('loading')).toBe('lazy')
  expect(frame.classList.contains('pointer-events-none')).toBe(true)
  expect(frame.tabIndex).toBe(-1)
  expect(frame.closest('[inert]')).toBeTruthy()
  expect(frame.closest('a, button')).toBeNull()
  act(() => visible(false))
  expect(container.querySelector('iframe')).toBeNull()
  unmount()
  expect(disconnect).toHaveBeenCalled()
})

it('renders a worker without a URL or simulated output', () => {
  const { container } = render(<AppCard app={{ ...app, worker: true, host: undefined, preview: undefined, status: 'Running' }} />)
  expect(screen.getByText('Background worker')).toBeTruthy()
  expect(container.querySelector('iframe')).toBeNull()
  expect(container.textContent).not.toContain('example.test')
})
