import { ListEmpty } from '@/components/layout/shell/list-empty'
import { KeyRound, Boxes, SlidersHorizontal, Settings2 } from 'lucide-react'
import { PageViews } from '@/components/layout/shell/page-views'
import { replayMask } from '@/lib/replay-privacy'
import { SkelRows } from '@everstack/ui/rows'
import type { ProviderStatus } from '@/server/providers'
import { ProviderModels } from './provider-models'
import { modelOptions } from './model-selection'
import { providerHost, type ProviderView } from './providers-table'
import { useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { useConfigureProvider, useProvider, providerKeys } from '@/hooks/vault/use-providers'
import type { ConfigureProviderParams } from '@/server/providers'
import { toast } from '@everstack/ui/components'
import { ModelDiscoveryDialog } from './model-discovery-dialog'
import { useCustomModels } from '@/hooks/use-model-discovery'
import { APIKeyRow } from './api-key-row'
import { ProviderDisplay } from './provider-icon'
import {
  useProviderAPIKeys,
  useAddProviderAPIKey,
  useUpdateAPIKeyWeight,
  useToggleAPIKey,
  useDeleteProviderAPIKey,
} from '@/hooks/vault/use-provider-api-keys'
import type { ModelParameter } from '@everstack/proto/everstack/providers/providers_pb'
import { ParameterControl } from './parameter-control'

const {
  Sheet,
  SheetContent,
  SheetHeader,
  SheetTitle,
  SheetDescription,
  Dialog,
  DialogTitle,
  DialogContent,
  DialogDescription,
  DialogFooter,
  Button,
  Input,
  Label,
  Checkbox,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} = ui

interface ConfigureProviderSheetProps {
  open: boolean
  onOpenChange: (open: boolean) => void
  providerName: string | null
  initialModelSearch?: string
  initialView?: ProviderView
}

type ModelParameterValues = Record<string, Record<string, string>>

const MODEL_PARAMETERS_SETTING = 'model_parameters'
const REASONING_PARAMETER_KEYS = ['reasoning_effort', 'reasoning_budget_tokens', 'reasoning_enabled'] as const

function isReasoningParameterKey(key: string) {
  return (REASONING_PARAMETER_KEYS as readonly string[]).includes(key)
}
// The request parameters a provider-wide default may set, mirroring the
// backend's providerParameterKeys. Which of these a given provider actually
// shows is decided by its catalog; this list only says which custom_settings
// keys belong to the parameter tier at all, so that reading and writing them
// stay symmetric and unrelated settings are left alone.
function parseModelParameterValues(value?: string): ModelParameterValues {
  if (!value) return {}
  try {
    const parsed = JSON.parse(value)
    return parsed && typeof parsed === 'object' ? (parsed as ModelParameterValues) : {}
  } catch {
    return {}
  }
}

// The gateway seeds a placeholder "config" model for providers configured
// entirely from YAML. It is not a real model and must not reach the picker.
function isSyntheticModelName(name: string) {
  return name.trim().toLowerCase() === 'config'
}

const PROVIDER_PARAMETER_KEYS = [
  'max_output_tokens',
  'temperature',
  'top_p',
  'top_k',
  'frequency_penalty',
  'presence_penalty',
  'seed',
  'verbosity',
  'reasoning_effort',
  'reasoning_budget_tokens',
  'reasoning_enabled',
] as const

// `max_tokens` is what this tier called the output cap before the model tier
// named the same control `max_output_tokens`. Read either, write the latter.
const LEGACY_MAX_TOKENS_KEY = 'max_tokens'

function readProviderParameters(customSettings: Record<string, string> | undefined): Record<string, string> {
  const values: Record<string, string> = {}
  for (const key of PROVIDER_PARAMETER_KEYS) {
    const value = customSettings?.[key]
    if (value !== undefined && value !== '') values[key] = value
  }
  const legacyMaxTokens = customSettings?.[LEGACY_MAX_TOKENS_KEY]
  if (legacyMaxTokens && !values.max_output_tokens) {
    values.max_output_tokens = legacyMaxTokens
  }
  return values
}

/**
 * Every control any enabled model accepts, deduplicated, with the widest
 * bounds offered for each. A provider-wide value only reaches the models that
 * declare that control - the gateway drops it for the rest - so showing the
 * union costs nothing and setting one control does not require every model to
 * agree on it.
 */
function providerTierParameters(models: { name: string; parameters: ModelParameter[] }[]): ModelParameter[] {
  const byKey = new Map<string, ModelParameter>()
  for (const model of models) {
    for (const parameter of model.parameters) {
      const seen = byKey.get(parameter.key)
      if (!seen) {
        byKey.set(parameter.key, parameter)
        continue
      }
      byKey.set(parameter.key, {
        ...seen,
        hasMinValue: seen.hasMinValue && parameter.hasMinValue,
        minValue: Math.min(seen.minValue, parameter.minValue),
        hasMaxValue: seen.hasMaxValue && parameter.hasMaxValue,
        maxValue: Math.max(seen.maxValue, parameter.maxValue),
        options: Array.from(new Set([...seen.options, ...parameter.options])),
      })
    }
  }
  return Array.from(byKey.values())
}

export function ConfigureProviderSheet(props: ConfigureProviderSheetProps) {
  const { providerName, open, onOpenChange } = props
  const provider = useProvider(open && providerName ? providerName : undefined)
  if (!open || !providerName) return null
  const status = provider.data?.provider
  if (!status?.catalog) {
    return (
      <Sheet open onOpenChange={onOpenChange}>
        <SheetContent className="w-full sm:max-w-2xl">
          <SheetHeader>
            <SheetTitle>Provider setup</SheetTitle>
            <SheetDescription className="sr-only">Load provider configuration</SheetDescription>
          </SheetHeader>
          {provider.isLoading ? (
            <SkelRows count={4} label="Loading provider" lines={2} />
          ) : (
            <div className="space-y-3 p-4 text-sm text-brand-main-100" role="alert">
              Could not load this provider.
              <Button variant="outline" onClick={() => void provider.refetch()}>
                Try again
              </Button>
            </div>
          )}
        </SheetContent>
      </Sheet>
    )
  }
  // A fresh draft on each open keeps credentials out of the next provider's form.
  return <ProviderEditor key={providerName} {...props} providerName={providerName} status={status} />
}

function ProviderEditor({
  onOpenChange,
  providerName,
  initialModelSearch = '',
  initialView = 'connection',
  status,
}: ConfigureProviderSheetProps & { providerName: string; status: ProviderStatus }) {
  const [original] = useState(status)
  const catalog = original.catalog!
  const configuration = original.configuration
  const providerConfigId = configuration?.id
  const creating = !providerConfigId
  const saved = configuration?.customSettings
  const baseline = configuration?.enabledModels.filter((id) => !isSyntheticModelName(id)) ?? []
  const alias = saved?.default_alias
  const initialDefault = alias && baseline.includes(alias) ? alias : ''
  const endpoint = configuration?.customBaseUrl || catalog.baseUrl
  const queryClient = useQueryClient()
  const [activeTab, setActiveTab] = useState<ProviderView>(initialView)
  const [customBaseUrl, setCustomBaseUrl] = useState(endpoint)
  const [isDefaultProvider, setIsDefaultProvider] = useState(saved?.default === 'true')
  const [defaultModel, setDefaultModel] = useState(initialDefault)
  const [selectedModels, setSelectedModels] = useState(() => new Set(baseline))
  const [parameterModel, setParameterModel] = useState(initialDefault || baseline[0] || '')
  const [modelParameterValues, setModelParameterValues] = useState<ModelParameterValues>(() =>
    parseModelParameterValues(saved?.[MODEL_PARAMETERS_SETTING]),
  )
  const [providerParameterValues, setProviderParameterValues] = useState(() => readProviderParameters(saved))
  const [discoveryDialogOpen, setDiscoveryDialogOpen] = useState(false)
  const [addedModel, setAddedModel] = useState('')
  const [showAddKeyForm, setShowAddKeyForm] = useState(false)
  const [newKeyName, setNewKeyName] = useState(creating ? 'Primary' : '')
  const [newKeyValue, setNewKeyValue] = useState('')
  const [newKeyWeight, setNewKeyWeight] = useState('1')
  const [modelSearchQuery, setModelSearchQuery] = useState(initialModelSearch)
  const [closePrompt, setClosePrompt] = useState(false)
  const [deleteKey, setDeleteKey] = useState('')
  const [error, setError] = useState('')
  const configureProviderMutation = useConfigureProvider()
  const custom = useCustomModels(providerName)
  const keys = useProviderAPIKeys(providerConfigId)
  const addKeyMutation = useAddProviderAPIKey()
  const updateWeightMutation = useUpdateAPIKeyWeight()
  const toggleKeyMutation = useToggleAPIKey()
  const deleteKeyMutation = useDeleteProviderAPIKey()
  const apiKeys = keys.data?.keys ?? []
  const options = modelOptions(
    catalog.models,
    custom.data?.models ?? [],
    addedModel ? [...baseline, addedModel] : baseline,
  )
  const uniqueCatalogModelsList = options.flatMap((m) => (m.metadata ? [m.metadata] : []))
  const isMetaProvider = catalog.providerType === 'meta'
  const hostChanged = !creating && endpoint.trim() !== customBaseUrl.trim()
  const storedKeysBlockChange =
    hostChanged && apiKeys.some((k) => k.source !== 'config' || k.keyName !== 'Config API Key')
  const weight = Number(newKeyWeight)
  const validKey =
    !!newKeyName.trim() && !!newKeyValue.trim() && Number.isInteger(weight) && weight > 0 && weight <= 2147483647
  const validEndpoint = /^https?:\/\//i.test(customBaseUrl.trim()) && !!providerHost(customBaseUrl)
  const needsConnection =
    !validEndpoint ||
    (creating && !validKey) ||
    (hostChanged && (storedKeysBlockChange || !newKeyValue.trim() || !keys.isSuccess)) ||
    showAddKeyForm
  const busy =
    configureProviderMutation.isPending ||
    addKeyMutation.isPending ||
    updateWeightMutation.isPending ||
    toggleKeyMutation.isPending ||
    deleteKeyMutation.isPending
  const changed =
    !!newKeyValue ||
    newKeyName !== (creating ? 'Primary' : '') ||
    newKeyWeight !== '1' ||
    customBaseUrl !== endpoint ||
    isDefaultProvider !== (saved?.default === 'true') ||
    defaultModel !== initialDefault ||
    baseline.length !== selectedModels.size ||
    baseline.some((id) => !selectedModels.has(id)) ||
    JSON.stringify(modelParameterValues) !==
      JSON.stringify(parseModelParameterValues(saved?.[MODEL_PARAMETERS_SETTING])) ||
    JSON.stringify(providerParameterValues) !== JSON.stringify(readProviderParameters(saved))

  const requestClose = () => {
    if (!busy) {
      if (changed) setClosePrompt(true)
      else onOpenChange(false)
    }
  }
  const changeTab = (tab: ProviderView) => {
    setActiveTab(tab)
    setError('')
  }
  const changeModels = (next: Set<string>) => {
    const first = next.values().next().value ?? ''
    if (!next.has(defaultModel) && (defaultModel || !selectedModels.size)) setDefaultModel(first)
    if (!next.has(parameterModel)) setParameterModel(first)
    setSelectedModels(next)
  }

  const resetKey = () => {
    setNewKeyName('')
    setNewKeyValue('')
    setNewKeyWeight('1')
    setShowAddKeyForm(false)
    setError('')
  }
  async function keyAction(action: () => Promise<unknown>, message: string) {
    if (busy) return
    setError('')
    try {
      await action()
      toast.success(message)
      void queryClient.invalidateQueries({ queryKey: providerKeys.all })
    } catch {
      setError('Could not update the key. Check your access and key details, then try again.')
    }
  }
  async function addKey() {
    if (!providerConfigId || !validKey || hostChanged) return
    await keyAction(async () => {
      await addKeyMutation.mutateAsync({
        providerConfigId,
        keyName: newKeyName.trim(),
        apiKey: newKeyValue.trim(),
        weight,
      })
      resetKey()
    }, 'API key added')
  }
  const save = async () => {
    if (busy || needsConnection || !selectedModels.size) return
    setError('')
    // Rebuild custom_settings from what the sheet owns: the provider-wide
    // parameter tier, the model tier, and the default-provider flags. Anything
    // else a configuration carries is preserved untouched.
    const customSettings: Record<string, string> = {
      ...(configuration?.customSettings || {}),
    }
    delete customSettings.default
    delete customSettings.default_alias
    delete customSettings[MODEL_PARAMETERS_SETTING]
    delete customSettings[LEGACY_MAX_TOKENS_KEY]
    for (const key of PROVIDER_PARAMETER_KEYS) delete customSettings[key]
    for (const [key, value] of Object.entries(providerParameterValues)) {
      if (value !== '') customSettings[key] = value
    }

    if (isDefaultProvider) customSettings.default = 'true'
    if (defaultModel) customSettings.default_alias = defaultModel
    const configuredModelParameters = Object.fromEntries(
      Object.entries(modelParameterValues)
        .filter(([modelName]) => selectedModels.has(modelName))
        .map(([modelName, values]) => [
          modelName,
          Object.fromEntries(Object.entries(values).filter(([, value]) => value !== '')),
        ])
        .filter(([, values]) => Object.keys(values).length > 0),
    )
    if (Object.keys(configuredModelParameters).length > 0) {
      customSettings[MODEL_PARAMETERS_SETTING] = JSON.stringify(configuredModelParameters)
    }

    const params: ConfigureProviderParams = {
      providerName,
      ...(creating
        ? { apiKey: newKeyValue.trim(), apiKeyName: newKeyName.trim(), apiKeyWeight: weight }
        : hostChanged
          ? { apiKey: newKeyValue.trim() }
          : {}),
      enabledModels: Array.from(selectedModels),
      customBaseUrl: customBaseUrl.trim(),
      customSettings,
    }
    try {
      await configureProviderMutation.mutateAsync(params)
      void queryClient.invalidateQueries({ queryKey: ['gateway-models'] })
      if (hostChanged) void keys.refetch()
      toast.success(catalog.displayName + (creating ? ' connected' : ' settings saved'))
      onOpenChange(false)
    } catch {
      setError('Could not save this provider. Check the endpoint, key and model settings, then try again.')
    }
  }
  const resetParameterDefaults = () => {
    if (!parameterModel) return
    setModelParameterValues((current) => {
      const next = { ...current }
      delete next[parameterModel]
      return next
    })
  }

  const setModelParameter = (modelName: string, key: string, value?: string) => {
    setModelParameterValues((current) => {
      const values = { ...(current[modelName] || {}) }
      if (value && isReasoningParameterKey(key)) {
        const conflicts =
          providerName === 'anthropic'
            ? key === 'reasoning_budget_tokens'
              ? ['reasoning_enabled']
              : key === 'reasoning_enabled'
                ? ['reasoning_budget_tokens']
                : []
            : REASONING_PARAMETER_KEYS.filter((reasoningKey) => reasoningKey !== key)
        for (const conflict of conflicts) delete values[conflict]
      }
      if (value === undefined || value === '') delete values[key]
      else values[key] = value

      const next = { ...current }
      if (Object.keys(values).length === 0) delete next[modelName]
      else next[modelName] = values
      return next
    })
  }

  const selectedParameterModel = uniqueCatalogModelsList.find((model) => model.name === parameterModel)

  // Which provider-wide controls exist is a property of the provider the sheet
  // is open on, via the models enabled under it.
  const providerParameters = providerTierParameters(
    uniqueCatalogModelsList.filter((model) => selectedModels.has(model.name)),
  )

  const setProviderParameter = (key: string, value?: string) => {
    setProviderParameterValues((current) => {
      const next = { ...current }
      if (value === undefined || value === '') delete next[key]
      else next[key] = value
      return next
    })
  }

  const resetProviderDefaults = () => setProviderParameterValues({})

  const selectedVariantFor = (model: (typeof uniqueCatalogModelsList)[number]) =>
    model.variants.find((variant) =>
      Object.entries(variant.parameters).every(([key, value]) => modelParameterValues[model.name]?.[key] === value),
    )?.id || '__default__'

  const setModelVariant = (model: (typeof uniqueCatalogModelsList)[number], variantID: string) => {
    const variantKeys = new Set(model.variants.flatMap((variant) => Object.keys(variant.parameters)))
    setModelParameterValues((current) => {
      const values = { ...(current[model.name] || {}) }
      for (const key of variantKeys) delete values[key]
      const variant = model.variants.find((item) => item.id === variantID)
      if (variant) {
        const selectsReasoning = Object.keys(variant.parameters).some((key) => isReasoningParameterKey(key))
        if (selectsReasoning && providerName !== 'anthropic') {
          for (const key of REASONING_PARAMETER_KEYS) delete values[key]
        }
        Object.assign(values, variant.parameters)
      }

      const next = { ...current }
      if (Object.keys(values).length === 0) delete next[model.name]
      else next[model.name] = values
      return next
    })
  }

  const title = catalog.displayName || providerName
  const modelLabel = (name: string) => options.find((m) => m.id === name)?.label || name
  const keyFields = (
    <div className="grid gap-3">
      <Label className="grid gap-2">
        API key
        <Input
          type="password"
          autoComplete="new-password"
          placeholder="Paste your API key"
          value={newKeyValue}
          onChange={(e) => setNewKeyValue(e.target.value)}
        />
      </Label>
      <div className="grid grid-cols-[1fr_6rem] gap-3">
        <Label className="grid min-w-0 gap-2">
          Key name
          <Input value={newKeyName} placeholder="Production" onChange={(e) => setNewKeyName(e.target.value)} />
        </Label>
        <Label className="grid gap-2">
          Weight
          <Input
            type="number"
            min="1"
            step="1"
            value={newKeyWeight}
            onChange={(e) => setNewKeyWeight(e.target.value)}
          />
        </Label>
      </div>
      <p className="text-xs text-brand-main-300">Higher weights send a larger share of requests to this key.</p>
    </div>
  )
  const modelCount = selectedModels.size
  const nextStep = needsConnection ? 'connection' : modelCount === 0 ? 'models' : null
  const saveLabel = creating ? 'Connect provider' : original.isActive ? 'Save changes' : 'Save and enable'
  const canContinue = !!nextStep && activeTab !== nextStep
  const keyToRemove = apiKeys.find((k) => k.id === deleteKey)
  const muted = 'text-xs leading-5 text-brand-main-300'
  const link = 'text-xs font-medium text-brand-main-100 hover:underline'
  const field = 'grid gap-2 text-sm font-medium text-brand-main-100'
  const section = 'es-rule-b space-y-4 px-4 py-5'
  return (
    <>
      <Sheet
        open
        onOpenChange={(value) => {
          if (!value) requestClose()
        }}
      >
        <SheetContent className="w-full bg-brand-main-900 text-brand-main-50 sm:max-w-2xl" {...replayMask}>
          <SheetHeader className="min-w-0 items-center gap-3 py-3">
            <ProviderDisplay providerName={providerName} isActive={original.isActive} />
            <div className="min-w-0">
              <SheetTitle className="truncate text-sm font-medium text-brand-main-50">
                {creating ? 'Connect ' : ''}
                {title}
              </SheetTitle>
              <SheetDescription className="truncate text-xs text-brand-main-300">
                {providerHost(customBaseUrl) || providerName}
                {!creating && !original.isActive && ' · Disabled'}
              </SheetDescription>
            </div>
          </SheetHeader>
          <div className="es-rule-b overflow-x-auto px-3 py-2">
            <PageViews<ProviderView>
              label="Provider settings"
              value={activeTab}
              onChange={changeTab}
              tabs={[
                { key: 'connection', label: 'Connection' },
                { key: 'models', label: 'Models', count: modelCount },
                { key: 'parameters', label: 'Parameters' },
              ]}
            />
          </div>
          {activeTab === 'connection' && (
            <div className="min-h-0 flex-1 overflow-y-auto">
              <section className={section}>
                {creating ? (
                  <>
                    {keyFields}
                    <p className={muted}>The key is saved when you connect this provider.</p>
                  </>
                ) : (
                  <>
                    <div className="flex items-center justify-between gap-3">
                      <div>
                        <h3 className="text-sm font-medium">API keys</h3>
                        <p className={muted}>Key changes take effect immediately.</p>
                      </div>
                      {!showAddKeyForm && (
                        <Button
                          variant="outline"
                          size="sm"
                          disabled={busy || hostChanged}
                          onClick={() => setShowAddKeyForm(true)}
                        >
                          Add key
                        </Button>
                      )}
                    </div>
                    {showAddKeyForm && (
                      <div className="es-rule-b space-y-3 pb-4">
                        {keyFields}
                        <div className="flex justify-end gap-2">
                          <Button size="sm" variant="outline" disabled={busy} onClick={resetKey}>
                            Cancel key
                          </Button>
                          <Button size="sm" disabled={busy || !validKey} onClick={addKey}>
                            {addKeyMutation.isPending ? 'Adding…' : 'Save key'}
                          </Button>
                        </div>
                      </div>
                    )}
                    {keys.isLoading && <SkelRows count={1} label="Loading keys" lines={2} />}
                    {keys.isError && (
                      <p className={muted} role="alert">
                        Could not load keys.{' '}
                        <button className={link} onClick={() => void keys.refetch()}>
                          Try again
                        </button>
                      </p>
                    )}
                    {keys.isSuccess && !apiKeys.length && !showAddKeyForm && (
                      <ListEmpty compact icon={KeyRound} title="No API keys">
                        Add a key to authenticate requests to this provider.
                      </ListEmpty>
                    )}
                    {apiKeys.map((k) => (
                      <APIKeyRow
                        key={k.id}
                        apiKey={k}
                        disabled={busy}
                        onUpdateWeight={(keyId, weight) =>
                          void keyAction(() => updateWeightMutation.mutateAsync({ keyId, weight }), 'Weight updated')
                        }
                        onToggle={(keyId, isActive) =>
                          void keyAction(
                            () => toggleKeyMutation.mutateAsync({ keyId, isActive }),
                            isActive ? 'Key enabled' : 'Key disabled',
                          )
                        }
                        onDelete={setDeleteKey}
                      />
                    ))}
                  </>
                )}
              </section>
              <section className={section}>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <Label htmlFor="provider-endpoint">API endpoint</Label>
                  {catalog.baseUrl && customBaseUrl !== catalog.baseUrl && (
                    <button
                      disabled={showAddKeyForm}
                      className={link}
                      onClick={() => {
                        setCustomBaseUrl(catalog.baseUrl)
                        if (!creating) setNewKeyValue('')
                      }}
                    >
                      Use provider default
                    </button>
                  )}
                </div>
                <Input
                  id="provider-endpoint"
                  type="url"
                  autoComplete="off"
                  placeholder="https://api.example.com/v1"
                  value={customBaseUrl}
                  disabled={showAddKeyForm}
                  onChange={(e) => {
                    setCustomBaseUrl(e.target.value)
                    if (!creating) setNewKeyValue('')
                  }}
                />
                {!validEndpoint && <p className={muted}>Enter a complete HTTP or HTTPS endpoint.</p>}
                {hostChanged &&
                  (storedKeysBlockChange ? (
                    <p className={muted}>
                      Stored keys cannot move to another endpoint. Keep the saved endpoint or remove its keys before
                      switching.
                    </p>
                  ) : (
                    <Label className={field}>
                      New key for this endpoint
                      <Input
                        type="password"
                        autoComplete="new-password"
                        value={newKeyValue}
                        onChange={(e) => setNewKeyValue(e.target.value)}
                      />
                    </Label>
                  ))}
                <p className={muted}>
                  {catalog.apiVersion && 'API version ' + catalog.apiVersion + ' · '}
                  {isMetaProvider ? 'Runtime model discovery' : 'Catalog models'}
                </p>
                {catalog.capabilities && (
                  <p className={muted}>
                    {Object.entries({
                      Chat: catalog.capabilities.chat,
                      Completions: catalog.capabilities.completions,
                      Embeddings: catalog.capabilities.embeddings,
                      Tools: catalog.capabilities.functionCalling,
                      Vision: catalog.capabilities.vision,
                      Streaming: catalog.capabilities.streaming,
                      'Fine-tuning': catalog.capabilities.fineTuning,
                      Assistants: catalog.capabilities.assistants,
                    })
                      .filter(([, present]) => present)
                      .map(([label]) => label)
                      .join(' · ')}
                  </p>
                )}
              </section>
              <section className={section}>
                <div className="flex items-start gap-3">
                  <Checkbox
                    id="provider-default"
                    checked={isDefaultProvider}
                    onCheckedChange={(v) => setIsDefaultProvider(v === true)}
                  />
                  <div>
                    <Label htmlFor="provider-default">Use as the default provider</Label>
                    <p className={muted}>
                      Use this provider when a request omits the provider. The first connection becomes the default
                      automatically.
                    </p>
                  </div>
                </div>
                <div className="space-y-2">
                  <Label htmlFor="provider-default-model">Default model</Label>
                  {modelCount ? (
                    <Select
                      value={defaultModel || '__none__'}
                      onValueChange={(v) => setDefaultModel(v === '__none__' ? '' : v)}
                    >
                      <SelectTrigger id="provider-default-model" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="__none__">No default model</SelectItem>
                        {Array.from(selectedModels, (id) => (
                          <SelectItem key={id} value={id}>
                            {id}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                  ) : (
                    <button
                      className="block text-sm text-brand-main-200 hover:underline"
                      onClick={() => changeTab('models')}
                    >
                      Choose models →
                    </button>
                  )}
                </div>
              </section>
            </div>
          )}
          {activeTab === 'models' && (
            <ProviderModels
              key={addedModel}
              options={options}
              selected={selectedModels}
              onSelect={changeModels}
              defaultModel={defaultModel}
              onDefault={setDefaultModel}
              onCopy={async (id) => {
                try {
                  await navigator.clipboard.writeText(id)
                  toast.success('Model ID copied')
                } catch {
                  toast.error('Could not copy model ID')
                }
              }}
              onDiscover={isMetaProvider ? () => setDiscoveryDialogOpen(true) : undefined}
              onParameters={(id) => {
                setParameterModel(id)
                changeTab('parameters')
              }}
              variantFor={selectedVariantFor}
              onVariant={setModelVariant}
              query={modelSearchQuery}
              setQuery={setModelSearchQuery}
              loadError={custom.isError}
              retry={() => void custom.refetch()}
            />
          )}
          {activeTab === 'parameters' && (
            <div className="min-h-0 flex-1 overflow-y-auto">
              {!modelCount ? (
                <ListEmpty icon={Boxes} title="No models selected" action={<Button variant="outline" onClick={() => changeTab('models')}>Choose models</Button>}>
                  Choose a model to configure its parameters.
                </ListEmpty>
              ) : (
                <>
                  <div className={section}>
                    <div className="flex items-center justify-between">
                      <h3 className="text-sm font-medium">Model overrides</h3>
                      {modelParameterValues[parameterModel] && (
                        <button className={link} onClick={resetParameterDefaults}>
                          Reset model
                        </button>
                      )}
                    </div>
                    <Select value={parameterModel} onValueChange={setParameterModel}>
                      <SelectTrigger aria-label="Model for overrides" className="w-full">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        {Array.from(selectedModels, (id) => (
                          <SelectItem key={id} value={id}>
                            {id}
                          </SelectItem>
                        ))}
                      </SelectContent>
                    </Select>
                    <p className={muted}>
                      Model settings override provider defaults. Values sent with a request take priority over both.
                    </p>
                    {selectedParameterModel?.parameters.length ? (
                      selectedParameterModel.parameters.map((p) => (
                        <ParameterControl
                          key={p.key}
                          parameter={p}
                          value={modelParameterValues[parameterModel]?.[p.key] || ''}
                          onChange={(v) => setModelParameter(parameterModel, p.key, v)}
                          fallbackLabel={providerParameterValues[p.key] ? 'Provider default' : 'Catalog default'}
                          setLabel="Model override"
                        />
                      ))
                    ) : (
                      <ListEmpty compact icon={SlidersHorizontal} title="No model controls">
                        This model has no configurable parameters.
                      </ListEmpty>
                    )}
                  </div>
                  <div className={section}>
                    <div className="flex items-center justify-between">
                      <h3 className="text-sm font-medium">Provider defaults</h3>
                      {Object.keys(providerParameterValues).length > 0 && (
                        <button className={link} onClick={resetProviderDefaults}>
                          Reset provider
                        </button>
                      )}
                    </div>
                    <p className={muted}>Each default applies to every selected model that supports it.</p>
                    {providerParameters.length ? (
                      providerParameters.map((p) => (
                        <ParameterControl
                          key={p.key}
                          parameter={p}
                          value={providerParameterValues[p.key] || ''}
                          onChange={(v) => setProviderParameter(p.key, v)}
                          fallbackLabel="Provider default"
                          setLabel="Provider override"
                        />
                      ))
                    ) : (
                      <ListEmpty compact icon={Settings2} title="No provider controls">
                        This provider has no shared parameters.
                      </ListEmpty>
                    )}
                  </div>
                </>
              )}
            </div>
          )}
          {error && (
            <p className="px-4 py-2 text-xs text-danger" role="alert">
              {error}
            </p>
          )}
          <div className="flex shrink-0 flex-wrap items-center justify-end gap-2 border-t border-[var(--es-edge)] px-4 py-3">
            <div className="min-w-0 flex-1 basis-full text-xs text-brand-main-200 sm:basis-40" aria-live="polite">
              <p className="truncate">
                {modelCount} selected{defaultModel ? ' · Default ' + modelLabel(defaultModel) : ''}
              </p>
              {needsConnection && (
                <p className={muted}>
                  {showAddKeyForm
                    ? 'Save or cancel the new key first.'
                    : creating
                      ? 'Add a key and endpoint to connect.'
                      : 'Check the connection settings.'}
                </p>
              )}
            </div>
            <Button variant="outline" disabled={busy} onClick={requestClose}>
              Cancel
            </Button>
            <Button
              disabled={busy || (!canContinue && (!!nextStep || !changed))}
              onClick={() => (nextStep ? changeTab(nextStep) : void save())}
            >
              {configureProviderMutation.isPending
                ? 'Saving…'
                : canContinue
                  ? nextStep === 'connection'
                    ? 'Connection settings'
                    : 'Choose models'
                  : saveLabel}
            </Button>
          </div>
        </SheetContent>
      </Sheet>
      {isMetaProvider && (
        <ModelDiscoveryDialog
          open={discoveryDialogOpen}
          onOpenChange={setDiscoveryDialogOpen}
          providerName={providerName}
          providerDisplayName={title}
          supportsDiscovery={catalog.supportsModelDiscovery}
          useStoredKey={!creating && !hostChanged}
          catalogIds={options.map((m) => m.id)}
          onAdded={(id) => {
            setAddedModel(id)
            changeModels(new Set([...selectedModels, id]))
            setModelSearchQuery(id)
          }}
          customBaseUrl={customBaseUrl}
        />
      )}
      <Dialog
        open={closePrompt || !!deleteKey}
        onOpenChange={(v) => {
          if (!v) {
            setClosePrompt(false)
            setDeleteKey('')
          }
        }}
      >
        <DialogContent {...replayMask}>
          <DialogTitle>{closePrompt ? 'Discard unsaved changes?' : 'Delete API key?'}</DialogTitle>
          <DialogDescription>
            {closePrompt
              ? 'Unsaved settings will be lost. Changes already saved to API keys will remain.'
              : 'Requests will stop using the key “' + (keyToRemove?.keyName || 'selected key') + '”.'}
          </DialogDescription>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => {
                setClosePrompt(false)
                setDeleteKey('')
              }}
            >
              {closePrompt ? 'Keep editing' : 'Cancel'}
            </Button>
            <Button
              variant="destructive"
              disabled={busy}
              onClick={() => {
                if (closePrompt) {
                  onOpenChange(false)
                  return
                }
                if (keyToRemove && keyToRemove.source !== 'config')
                  void keyAction(() => deleteKeyMutation.mutateAsync({ keyId: deleteKey }), 'Key deleted')
                setDeleteKey('')
              }}
            >
              {closePrompt ? 'Discard changes' : 'Delete key'}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </>
  )
}
