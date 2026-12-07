// Which model the console's own request can use. The launch center derives
// this from the chosen path; the map has no paths, so it reads the same
// sources directly: the user's providers, what the gateway can serve, and
// the free requests (cloud only).
import { useMemo } from 'react'
import { useConfiguredProviders } from '@/hooks/vault/use-providers'
import { useGatewayModels } from '@/hooks/deployments/use-gateway-models'
import { useModelTrial } from '@/hooks/billing/use-model-trial'
import {
  isUsableProvider,
  pickServableModel,
  pickTestModel,
  type ServableModels,
  type TestModel,
  type TestModelProvider,
} from '@/lib/first-request'
import type { ModelTrial } from '@/lib/model-trial'

const NO_PROVIDERS: TestModelProvider[] = []
const NO_SERVABLE: ServableModels[] = []

export interface MapModels {
  // A model on the user's own provider, or null.
  ownModel: TestModel | null
  // What the console request runs on: the own model, else the free one.
  testModel: TestModel | null
  trial: ModelTrial | null
  usingTrial: boolean
  loading: boolean
  // Catalog names of providers the user has set up ("openai", ...).
  ownProviders: string[]
}

export function useMapModels(): MapModels {
  const { data: providersData, isLoading: providersLoading } = useConfiguredProviders()
  const { data: servable, isLoading: servableLoading } = useGatewayModels()
  const { data: trialData, isLoading: trialLoading } = useModelTrial()
  return useMemo(() => {
    const usable = (providersData?.providers ?? NO_PROVIDERS).filter(isUsableProvider)
    const ownModel = pickTestModel(usable) ?? pickServableModel(servable ?? NO_SERVABLE)
    const trial = trialData ?? null
    const usingTrial = ownModel === null && trial?.state === 'active'
    return {
      ownModel,
      testModel: ownModel ?? (usingTrial && trial ? { provider: 'openai', model: trial.model } : null),
      trial,
      usingTrial,
      loading: providersLoading || servableLoading || trialLoading,
      ownProviders: usable
        .map((p) => p.catalog?.name ?? '')
        .filter((name): name is string => name !== ''),
    }
  }, [providersData, servable, trialData, providersLoading, servableLoading, trialLoading])
}
