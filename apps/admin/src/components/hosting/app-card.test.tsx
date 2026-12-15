// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import type { ReactNode } from 'react'
import { AppCard } from './app-card'
import type { AppNode } from './map-model'

vi.mock('@tanstack/react-router', () => ({
  Link: ({ children }: { children: ReactNode }) => <a href="/internal">{children}</a>,
}))
vi.mock('@/lib/api-url', () => ({ getApiBaseUrl: () => 'https://gateway.test' }))

const app: AppNode = {
  id: 'example', name: '<img src=x>', status: 'Live', worker: false,
  framework: 'Next.js', host: 'app.example.test',
  databases: [{ id: 'db', name: 'ledger', kind: 'postgres', status: 'ready', linked_apps: ['example'] }],
}

afterEach(cleanup)

it('shows a local mark, public address and escaped text without loading customer content', () => {
  const { container } = render(<AppCard app={app} />)
  expect(container.querySelector('[src]')).toBeNull()
  expect(screen.getByText('<img src=x>')).toBeTruthy()
  expect(screen.getByRole('link', { name: /app.example.test/ }).getAttribute('href')).toBe('/internal')
  expect(screen.getByText('Uses ledger')).toBeTruthy()
  expect(container.querySelector('svg title')?.textContent).toBe('Next.js')
})

it('reserves a top-aligned image slot and recovers after failure or a change of release', () => {
  const { container, rerender } = render(<AppCard app={{ ...app, previewImage: '/first.png' }} />)
  const image = container.querySelector('img')!
  expect(image.src).toBe('https://gateway.test/first.png')
  expect(image.getAttribute('alt')).toBe('')
  expect(image.getAttribute('loading')).toBe('lazy')
  expect(image.getAttribute('referrerpolicy')).toBe('no-referrer')
  expect(image.hasAttribute('data-ph-block')).toBe(true)
  expect(image.classList.contains('object-top')).toBe(true)
  expect(image.parentElement?.className).toContain('aspect-')
  const cover = image.parentElement
  fireEvent.error(image)
  expect(container.querySelector('img')).toBeNull()
  expect(cover?.textContent).toContain('app.example.test')
  expect(cover?.querySelector('svg title')?.textContent).toBe('Next.js')
  rerender(<AppCard app={{ ...app, previewImage: 'https://gateway.test/second.png' }} />)
  expect(container.querySelector('img')?.src).toBe('https://gateway.test/second.png')
})

it('ignores off-origin images and unknown framework labels', () => {
  const { container } = render(<AppCard app={{ ...app, framework: '<img>', previewImage: 'https://app.example.test/image' }} />)
  expect(container.querySelector('[src]')).toBeNull()
  expect(screen.getByText('HTTP app')).toBeTruthy()
  expect(screen.getByText('app.example.test')).toBeTruthy()
})

it.each(['Building', 'Stopped', 'Unhealthy', 'Unpublished'])('ignores stale images for a %s release', (status) => {
  const { container } = render(<AppCard app={{ ...app, status, previewImage: '/test.png' }} />)
  expect(container.querySelector('img')).toBeNull()
})

it('renders a worker without a URL or simulated output', () => {
  const { container } = render(<AppCard app={{ ...app, worker: true, host: undefined, status: 'Running', previewImage: '/test.png' }} />)
  expect(screen.getByText('Background worker')).toBeTruthy()
  expect(container.querySelector('img')).toBeNull()
  expect(container.textContent).not.toContain('example.test')
})
