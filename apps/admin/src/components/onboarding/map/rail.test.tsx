// @vitest-environment jsdom

import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { buildProgress } from '@/lib/onboarding-map/progress'
import { TrackRail } from './rail'

const STEPS = ['agent_connected', 'r1', 'r2', 'r3', 't1', 't2', 't3', 's1', 's2', 's3', 'a1', 'a2', 'a3']
const T0 = 1_800_000_000_000

const progress = buildProgress({
  steps: STEPS,
  milestones: [
    { id: 'r1', firstAtMs: T0, backfilled: false, client: '' },
    { id: 'r2', firstAtMs: T0 + 83_000, backfilled: false, client: '' },
  ],
})

function renderRail(over: Partial<Parameters<typeof TrackRail>[0]> = {}) {
  const props: Parameters<typeof TrackRail>[0] = {
    docked: true,
    track: progress.tracks[0],
    index: 0,
    progress,
    lit: progress.done,
    pending: new Set(),
    locked: false,
    selected: 'r3',
    ctx: { trial: true, provider: 0 },
    suggested: 'route',
    renderActions: (id) => <div data-testid={`actions-${id}`} />,
    onSelect: vi.fn(),
    onOpen: vi.fn(),
    onGoKey: vi.fn(),
    onClose: vi.fn(),
    ...over,
  }
  render(<TrackRail {...props} />)
  return props
}

afterEach(cleanup)

describe('TrackRail', () => {
  it('shows server-lit steps as done, with the time they landed', () => {
    renderRail()
    expect(screen.getByText('2 of 3 done')).toBeTruthy()
    expect(screen.getByText(/at 0:00$/)).toBeTruthy()
    expect(screen.getByText(/at 1:23$/)).toBeTruthy()
  })

  it('gives actions only to the open step', () => {
    renderRail()
    expect(screen.getByTestId('actions-r3')).toBeTruthy()
    expect(screen.queryByTestId('actions-r1')).toBeNull()
    expect(screen.queryByTestId('actions-r2')).toBeNull()
    expect(screen.getByText(/When it works/)).toBeTruthy()
  })

  it('does not mark a step done until the map has lit it', () => {
    // r2 is on the server but its moment is still playing.
    renderRail({ lit: new Set(['r1']), pending: new Set(['r2']), selected: 'r2' })
    expect(screen.getByText('1 of 3 done')).toBeTruthy()
    expect(screen.getByText('It worked. Landing on the map.')).toBeTruthy()
    expect(screen.queryByTestId('actions-r2')).toBeNull()
  })

  it('lets a later step be opened', () => {
    const props = renderRail({ lit: new Set(), selected: 'r1' })
    fireEvent.click(screen.getByRole('button', { name: 'Add your own model key' }))
    expect(props.onSelect).toHaveBeenCalledWith('r3')
  })

  it('explains a locked track and points at the key step', () => {
    const props = renderRail({ track: progress.tracks[3], index: 3, locked: true, selected: 'a1' })
    expect(screen.getByText('Agents run on your own key')).toBeTruthy()
    expect(screen.queryByTestId('actions-a1')).toBeNull()
    fireEvent.click(screen.getByRole('button', { name: /Go to the key step/ }))
    expect(props.onGoKey).toHaveBeenCalled()
  })

  it('offers the next part when a track is finished', () => {
    const lit = new Set(['r1', 'r2', 'r3'])
    const props = renderRail({ lit, selected: null, suggested: 'trace' })
    expect(screen.getByText('Route calls: done')).toBeTruthy()
    fireEvent.click(screen.getByRole('button', { name: 'Trace your app' }))
    expect(props.onOpen).toHaveBeenCalledWith('trace')
  })
})
