// What the rail's real actions share: the gateway's address, the keys held
// in memory, the first sandbox and agent, and a way to say "the user just
// acted, listen for the result".
import { createContext, useContext } from 'react'
import type { TestKey } from '../first-request'
import type { MapModels } from './use-map-models'

export const SETUP_KEY_NAME = 'Agent setup'

export interface MapActions {
  // This instance's own origin, without a trailing slash.
  base: string
  lit: ReadonlySet<string>
  // The user acted on a step (or the kit): poll fast until it lands.
  listen: (key: string) => void
  // The "Agent setup" key, for anything that runs outside the console. Its
  // secret is shown once by the server and only ever held in memory here.
  setupKey: TestKey | null
  setupKeyPending: boolean
  setupKeyError: string | null
  // A key by that name exists from an earlier visit; its secret is gone.
  setupKeyExists: boolean
  // The key list has answered, so `setupKeyExists` can be trusted.
  keysLoaded: boolean
  createSetupKey: () => Promise<TestKey | null>
  // The console's own "Onboarding key", minted by the prompt box.
  testKey: TestKey | null
  setTestKey: (key: TestKey | null) => void
  models: MapModels
  orgId: string
  email: string
  // The sandbox started from the rail in this visit, if any.
  sandboxId: string | null
  agent: { id: string; name: string; model: string } | null
  noteSandbox: (id: string) => void
  noteAgent: (id: string) => void
  setSandboxLine: (line: string) => void
}

export const MapActionsContext = createContext<MapActions | null>(null)

export function useMapActions(): MapActions {
  const value = useContext(MapActionsContext)
  if (!value) throw new Error('useMapActions needs a MapActionsContext provider')
  return value
}
