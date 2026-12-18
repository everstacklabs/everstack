// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SandboxForm } from './sandbox-form'
import type { FeaturesConfig } from './types'

vi.mock('@everstack/ui/icons', () => ({ Iconify: { Icon: () => null } }))
afterEach(cleanup)

function showRates(enabled: boolean) {
  const config = {
    sandbox: {
      enabled: true,
      maxCpu: 1,
      maxMemoryMb: 1024,
      maxDiskMb: 100 * 1024,
      pricing: { enabled },
    },
  } as FeaturesConfig
  render(<SandboxForm config={config} onChange={() => {}} />)
}

describe('configured sandbox cost', () => {
  it('shows the actual chargeable disk and both marginal rates', () => {
    showRates(true)
    fireEvent.click(screen.getByText('Additional pricing options'))
    expect(screen.getByText('30.00 GiB-hr/hr')).toBeTruthy()
    expect(screen.getByText('50.00 GiB-hr/hr')).toBeTruthy()
    expect(screen.getByText('$0.000166644/GiB-hr')).toBeTruthy()
    expect(screen.getByText('$0.000208305/GiB-hr')).toBeTruthy()
    expect(screen.getAllByText('$0.082015').length).toBeGreaterThan(0)
  })

  it('never itemizes nonzero charges when pricing is off', () => {
    showRates(false)
    expect(screen.queryByText('Additional pricing options')).toBeNull()
    expect(screen.getByText(/pricing is currently disabled/)).toBeTruthy()
  })
})
