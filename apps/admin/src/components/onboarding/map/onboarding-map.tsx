// The console's first screen for a new instance: the map. This file is the
// container. It reads the server's progress, the session, the models and the
// keys, and hands a presentational shell everything it draws. Design:
// docs/design/onboarding-map.md.
import { useCallback, useMemo, useRef, useState } from 'react'
import { ApiKeyType } from '@everstack/proto/everstack/api_key/v1/api_key_pb'
import { useSession } from '@/hooks/auth/use-auth'
import { useApiKeys, useCreateApiKey } from '@/hooks/vault/use-api-keys'
import { useAgents } from '@/hooks/deployments/use-agents'
import { useListeningStore, useOnboardingProgress } from '@/hooks/use-onboarding-progress'
import { useOnboardingStore } from '@/stores/onboarding-store'
import { agentClientLabel } from '@/lib/onboarding-map/progress'
import type { TestKey } from '../first-request'
import { gatewayBase } from '../shared'
import { KitPanel } from './kit-panel'
import { MapActionsContext, SETUP_KEY_NAME, type MapActions } from './map-actions'
import type { ProviderRow } from './map-canvas'
import { MapShell } from './map-shell'
import type { MomentEngine } from './moments'
import { StepActions } from './step-actions'
import { useMapModels, type MapModels } from './use-map-models'
import { useMoments, type MomentEnv } from './use-moments'

// The provider column. The last row stands for the rest of the catalog.
const PROVIDERS: readonly { mark: string; name: string; id: string }[] = [
  { mark: 'OA', name: 'OpenAI', id: 'openai' },
  { mark: 'An', name: 'Anthropic', id: 'anthropic' },
  { mark: 'Go', name: 'Google', id: 'google' },
  { mark: 'Mi', name: 'Mistral', id: 'mistral' },
  { mark: '+', name: 'More providers', id: '' },
]

export function providerRows(models: MapModels): { rows: ProviderRow[]; active: number } {
  const own = new Set(models.ownProviders)
  const known = new Set(PROVIDERS.map((p) => p.id))
  const rows = PROVIDERS.map((p) => {
    let caption = ''
    if (p.id && own.has(p.id)) caption = 'Your key'
    else if (!p.id && [...own].some((name) => !known.has(name))) caption = 'Your key'
    else if (p.id === 'openai' && models.usingTrial && models.trial) {
      caption = `${models.trial.remaining} free left`
    }
    return { mark: p.mark, name: p.name, caption }
  })
  // Model calls go to the provider of the model the console would use: a
  // named row when it has one, "more" for any other, OpenAI by default.
  const provider = models.testModel?.provider
  const at = PROVIDERS.findIndex((p) => p.id !== '' && p.id === provider)
  return { rows, active: at >= 0 ? at : provider ? PROVIDERS.length - 1 : 0 }
}

function hostOf(base: string): string {
  try {
    return new URL(base).host
  } catch {
    return base.replace(/^https?:\/\//, '')
  }
}

const INITIAL_ENV: MomentEnv = { provider: 0, agentsLocked: false, locked: new Set() }

export function OnboardingMap() {
  const { data: session } = useSession()
  const orgId = session?.user?.organizations?.[0]?.id ?? ''
  const email = session?.user?.user?.email ?? ''
  const base = useMemo(() => gatewayBase(), [])

  const { progress, loaded, failed } = useOnboardingProgress()
  const listen = useListeningStore((s) => s.listen)
  const models = useMapModels()
  const dismiss = useOnboardingStore((s) => s.dismiss)
  const markCelebrationShown = useOnboardingStore((s) => s.markCelebrationShown)

  // ── Moments ────────────────────────────────────────────────────────────
  const engineRef = useRef<MomentEngine | null>(null)
  const envRef = useRef<MomentEnv>(INITIAL_ENV)
  const [toast, setToast] = useState<string | null>(null)
  const { lit, pending, ready } = useMoments({
    progress,
    loaded,
    tenantId: orgId,
    engineRef,
    envRef,
    notify: setToast,
  })

  // ── Keys ───────────────────────────────────────────────────────────────
  const { data: apiKeys, isSuccess: keysLoaded } = useApiKeys()
  const createApiKey = useCreateApiKey()
  const [testKey, setTestKey] = useState<TestKey | null>(null)
  const [setupKey, setSetupKey] = useState<TestKey | null>(null)
  const [setupKeyError, setSetupKeyError] = useState<string | null>(null)
  const [setupKeyPending, setSetupKeyPending] = useState(false)
  const creating = useRef<Promise<TestKey | null> | null>(null)
  const setupKeyRef = useRef<TestKey | null>(null)
  const mutateKey = createApiKey.mutateAsync
  // One key per visit: a second caller (the kit opening twice, a double
  // press) gets the same key or the same pending request.
  const createSetupKey = useCallback((): Promise<TestKey | null> => {
    if (setupKeyRef.current) return Promise.resolve(setupKeyRef.current)
    if (creating.current) return creating.current
    setSetupKeyError(null)
    setSetupKeyPending(true)
    const request = mutateKey({ name: SETUP_KEY_NAME, type: ApiKeyType.USER })
      .then((res) => {
        const id = res.apiKey?.id
        const secret = res.apiKey?.hash
        if (!id || !secret) throw new Error('No key was returned')
        const key = { id, secret }
        setupKeyRef.current = key
        setSetupKey(key)
        return key
      })
      .catch(() => {
        setSetupKeyError('The key could not be created. Try again, or make one under API keys.')
        return null
      })
      .finally(() => {
        creating.current = null
        setSetupKeyPending(false)
      })
    creating.current = request
    return request
  }, [mutateKey])
  const setupKeyExists =
    setupKey === null && (apiKeys ?? []).some((k) => k.name === SETUP_KEY_NAME)

  // ── The first agent and sandbox ────────────────────────────────────────
  const { data: agents } = useAgents()
  const [agentId, setAgentId] = useState<string | null>(null)
  const [sandboxId, setSandboxId] = useState<string | null>(null)
  const [sandboxLine, setSandboxLine] = useState('')
  const agentDef = agents?.find((x) => x.id === agentId) ?? agents?.[0] ?? null
  const agent = useMemo(
    () => (agentDef ? { id: agentDef.id, name: agentDef.name, model: agentDef.model } : null),
    [agentDef],
  )

  // Agents need a model of the user's own: free requests cannot call tools.
  // A key added here lights r3; a provider set up in config never does, so
  // either one unlocks.
  const agentsLocked = !lit.has('r3') && models.ownModel === null && !models.loading

  const actions: MapActions = useMemo(
    () => ({
      base,
      lit,
      listen,
      setupKey,
      setupKeyPending,
      setupKeyError,
      setupKeyExists,
      keysLoaded,
      createSetupKey,
      testKey,
      setTestKey,
      models,
      orgId,
      email,
      sandboxId,
      agent,
      noteSandbox: setSandboxId,
      noteAgent: setAgentId,
      setSandboxLine,
    }),
    [
      base,
      lit,
      listen,
      setupKey,
      setupKeyPending,
      setupKeyError,
      setupKeyExists,
      keysLoaded,
      createSetupKey,
      testKey,
      models,
      orgId,
      email,
      sandboxId,
      agent,
    ],
  )

  const { rows, active } = useMemo(() => providerRows(models), [models])
  const facts = useMemo(
    () => ({
      host: hostOf(base),
      providers: rows,
      provider: active,
      agentsLocked,
      agentName: agent?.name ?? '',
      agentClient: agentClientLabel(progress.agentClient),
      sandboxLine,
    }),
    [base, rows, active, agentsLocked, agent, progress.agentClient, sandboxLine],
  )

  const leave = useCallback(() => {
    markCelebrationShown()
    dismiss()
  }, [markCelebrationShown, dismiss])

  const renderActions = useCallback((stepId: string) => <StepActions stepId={stepId} />, [])
  const renderKit = useCallback(
    (props: { docked: boolean; onClose: () => void }) => (
      <KitPanel {...props} agentClient={progress.agentClient} agentsLocked={agentsLocked} />
    ),
    [progress.agentClient, agentsLocked],
  )

  return (
    <MapActionsContext.Provider value={actions}>
      <MapShell
        progress={progress}
        lit={lit}
        pending={pending}
        ready={ready}
        failed={failed}
        facts={facts}
        trial={models.usingTrial}
        engineRef={engineRef}
        envRef={envRef}
        toast={toast}
        onToast={setToast}
        renderActions={renderActions}
        renderKit={renderKit}
        onDismiss={leave}
      />
    </MapActionsContext.Provider>
  )
}

export default OnboardingMap
