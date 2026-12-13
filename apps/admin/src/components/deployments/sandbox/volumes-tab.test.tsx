// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen, within } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'

const measured = '2026-12-10T12:00:00Z'
const volumes = [
    { id: 'pending', name: 'First sweep', usedBytes: 0 },
    { id: 'empty', name: 'Empty', usageMeasuredAt: measured },
    { id: 'measured', name: 'Measured', usedBytes: '1073741824', sizeBytes: '2147483648', usageMeasuredAt: measured },
]
const create = vi.fn()
vi.mock('@/hooks/deployments/use-sandbox', () => ({
    useVolumes: () => ({ data: { volumes }, isLoading: false }),
    useCreateVolume: () => ({ mutate: create, isPending: false }),
    useDeleteVolume: () => ({ mutate: vi.fn(), isPending: false }),
}))

import { VolumesTab } from './volumes-tab'

afterEach(cleanup)

it('distinguishes missing usage and measured zero and shows binary units', () => {
    render(<VolumesTab />)
    expect(screen.getByRole('row', { name: /First sweep/ }).textContent).toContain('Not measured')
    expect(screen.getByRole('row', { name: /Empty/ }).textContent).toContain('0 B')
    const row = screen.getByRole('row', { name: /Measured/ })
    expect(within(row).getByText('1.0 GiB')).toBeTruthy()
    expect(within(row).getByText('2.0 GiB')).toBeTruthy()
    expect(row.querySelector('time')?.dateTime).toBe(measured)
})

it('explains the estimate in the creation dialog and rejects fractional GiB', () => {
    render(<VolumesTab />)
    fireEvent.click(screen.getByRole('button', { name: 'New Volume' }))
    const dialog = screen.getByRole('dialog')
    expect(dialog.textContent).toContain('Storage estimates do not debit Cloud credits')
    fireEvent.change(within(dialog).getByLabelText('Name'), { target: { value: 'sample' } })
    fireEvent.change(within(dialog).getByRole('spinbutton'), { target: { value: '0.25' } })
    expect((within(dialog).getByRole('button', { name: /create/i }) as HTMLButtonElement).disabled).toBe(true)
    expect(create).not.toHaveBeenCalled()
})
