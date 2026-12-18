// @vitest-environment jsdom
import { cleanup, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { DashboardsMenu } from './dashboards-menu'

vi.mock('@/hooks/observability/use-custom-dashboards', () => ({
  useCustomDashboards: () => ({ data: { dashboards: [{ id: 'one', name: 'Service health', canEdit: true }], canCreate: false } }),
  useCreateCustomDashboard: () => ({}),
}))
vi.mock('./dashboard-dialogs', () => ({ DashboardDetailsDialog: () => null, ENTERPRISE_NOTE: '', openUpgrade: vi.fn(), toastDashboardError: vi.fn() }))
afterEach(cleanup)
it.each([true, false])('names the open dashboard through visible text (%s)', (open) => {
  render(<DashboardsMenu activeId={open ? 'one' : undefined} activeTab="overview" upgradeUrl="/settings/billing" onOpen={vi.fn()} />)
  const trigger = screen.getByRole('button', { name: open ? 'Service health' : 'Dashboards' })
  expect(trigger.hasAttribute('aria-label')).toBe(false)
})
