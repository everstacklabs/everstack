// @vitest-environment jsdom
import { cleanup, fireEvent, render, screen } from '@testing-library/react'
import { afterEach, expect, it, vi } from 'vitest'
import { VoiceProfilesList } from './voice-profiles-list'

const state = vi.hoisted(() => ({ profiles: [] as any[], configs: [] as any[], navigate: vi.fn() }))
vi.mock('@/hooks/deployments/use-voice', () => ({ useVoiceProfiles: () => ({ data: state.profiles }), useDeleteVoiceProfile: () => ({}) }))
vi.mock('@/hooks/settings/use-storage', () => ({ useStorageConfigs: () => ({ data: state.configs, isLoading: false }) }))
vi.mock('@/hooks/deployments/use-audio', () => ({ useTextToSpeech: () => ({}) }))
vi.mock('@/hooks/auth', () => ({ useSession: () => ({}) }))
vi.mock('@tanstack/react-router', () => ({ useNavigate: () => state.navigate }))
vi.mock('@/server/storage', () => ({ getPresignedDownloadURL: vi.fn() }))
vi.mock('./voice-profile-sheet', () => ({ VoiceProfileSheet: () => null }))
vi.mock('@/components/ee/feature-gated-error', () => ({ FeatureGatedError: () => null }))
vi.mock('@/ui/table', () => ({ ResponsiveTable: () => <div>Profiles</div> }))
afterEach(() => { cleanup(); state.profiles = []; state.configs = []; vi.clearAllMocks() })

it('explains a disabled create action for existing profiles with one storage action', () => {
  state.profiles = [{ id: 'one', name: 'Narrator' }]
  render(<VoiceProfilesList query="" onQueryChange={vi.fn()} />)
  expect(screen.getAllByRole('button', { name: 'New voice profile' }).every((button) => (button as HTMLButtonElement).disabled)).toBe(true)
  expect(screen.getByText('Object storage is required to create voice profiles.')).toBeTruthy()
  expect(screen.getAllByRole('button', { name: 'Configure storage' })).toHaveLength(1)
  fireEvent.click(screen.getByRole('button', { name: 'Configure storage' }))
  expect(state.navigate).toHaveBeenCalledWith({ to: '/storage/overview' })
})
it('keeps the empty state storage action single', () => {
  render(<VoiceProfilesList query="" onQueryChange={vi.fn()} />)
  expect(screen.getAllByRole('button', { name: 'Configure storage' })).toHaveLength(1)
  expect(screen.queryByText('Object storage is required to create voice profiles.')).toBeNull()
})
it('enables creation and omits the note when storage is configured', () => {
  state.profiles = [{ id: 'one', name: 'Narrator' }]
  state.configs = [{ id: 'storage' }]
  render(<VoiceProfilesList query="" onQueryChange={vi.fn()} />)
  expect(screen.getAllByRole('button', { name: 'New voice profile' }).every((button) => !(button as HTMLButtonElement).disabled)).toBe(true)
  expect(screen.queryByRole('button', { name: 'Configure storage' })).toBeNull()
})
