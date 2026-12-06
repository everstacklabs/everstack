// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { createMemoryHistory, createRootRoute, createRoute, createRouter, Link, Outlet, RouterProvider } from '@tanstack/react-router'
import { afterEach, expect, it } from 'vitest'
import { useDisplayedPathname } from './use-displayed-pathname'

afterEach(cleanup)

it('keeps the shell on the list until the sandbox console commits', async () => {
  const listPath = '/deployments/sandboxes'
  const detailPath = listPath + '/example'
  let finishLoading!: () => void
  const pending = new Promise<void>((resolve) => { finishLoading = resolve })
  function Frame() {
    return <><header>{useDisplayedPathname()}</header><Outlet /></>
  }
  const root = createRootRoute({ component: Frame })
  const list = createRoute({
    getParentRoute: () => root, path: listPath,
    component: () => <Link to="/deployments/sandboxes/$sandboxId" params={{ sandboxId: 'example' }}>Open sandbox</Link>,
  })
  const detail = createRoute({
    getParentRoute: () => root, path: '/deployments/sandboxes/$sandboxId',
    loader: () => pending, component: () => <main>Console</main>,
  })
  const router = createRouter({
    routeTree: root.addChildren([list, detail]),
    history: createMemoryHistory({ initialEntries: [listPath] }),
  })
  render(<RouterProvider router={router} />)
  fireEvent.click(await screen.findByText('Open sandbox'))
  try {
    await waitFor(() => expect(router.state.location.pathname).toBe(detailPath))
    expect(screen.getByText('Open sandbox')).toBeTruthy()
    expect(screen.getByRole('banner').textContent).toBe(listPath)
  } finally {
    finishLoading()
  }
  await screen.findByText('Console')
  expect(screen.getByRole('banner').textContent).toBe(detailPath)
})
