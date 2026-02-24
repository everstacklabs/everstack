import {
  Input,
  Label,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
  Switch,
} from '@everstack/ui/components'
import { type FeaturesConfig, FEATURES_FIELD_METADATA } from './types'

interface FeaturesFormProps {
  config: FeaturesConfig
  onChange: (config: FeaturesConfig) => void
}

// Feature keys derived from the type - ensures type safety with proto
const FEATURE_KEYS = Object.keys(FEATURES_FIELD_METADATA) as Array<
  keyof typeof FEATURES_FIELD_METADATA
>

export function FeaturesForm({ config, onChange }: FeaturesFormProps) {
  const updateConfig = (updates: Partial<FeaturesConfig>) => {
    onChange({ ...config, ...updates })
  }

  const updateBoolean = (key: string, value: boolean) => {
    onChange({ ...config, [key]: value })
  }

  const updateMemory = (updates: NonNullable<FeaturesConfig['memory']>) => {
    updateConfig({ memory: updates })
  }

  const updateMemoryNested = (
    key: 'qdrant' | 'pinecone' | 'weaviate',
    updates: Record<string, unknown>,
  ) => {
    const current =
      (config.memory?.[key] as Record<string, unknown> | undefined) ?? {}
    updateMemory({
      ...(config.memory ?? {}),
      [key]: { ...current, ...updates },
    })
  }

  const updateServer = (
    updates: Partial<NonNullable<FeaturesConfig['server']>>,
  ) => {
    updateConfig({ server: { ...config.server, ...updates } })
  }

  const updateEdge = (
    updates: Partial<NonNullable<FeaturesConfig['edge']>>,
  ) => {
    updateConfig({ edge: { ...config.edge, ...updates } })
  }

  const updateSandbox = (
    updates: Partial<NonNullable<FeaturesConfig['sandbox']>>,
  ) => {
    updateConfig({ sandbox: { ...config.sandbox, ...updates } })
  }

  const updateSandboxNested = (
    key: 'docker' | 'kubernetes' | 'ssh' | 'portExposure' | 'firecracker',
    updates: Record<string, unknown>,
  ) => {
    const current =
      (config.sandbox?.[key] as Record<string, unknown> | undefined) ?? {}
    updateSandbox({ [key]: { ...current, ...updates } } as Partial<
      NonNullable<FeaturesConfig['sandbox']>
    >)
  }

  const updateSandboxPortExposureNested = (
    key: 'tls' | 'cors',
    updates: Record<string, unknown>,
  ) => {
    const current =
      (config.sandbox?.portExposure?.[key] as
        | Record<string, unknown>
        | undefined) ?? {}
    updateSandboxNested('portExposure', { [key]: { ...current, ...updates } })
  }

  const updateIsolatedFunctions = (
    updates: Partial<NonNullable<FeaturesConfig['isolatedFunctions']>>,
  ) => {
    updateConfig({
      isolatedFunctions: { ...config.isolatedFunctions, ...updates },
    })
  }

  const updateIsolatedPool = (updates: Record<string, unknown>) => {
    const pool = config.isolatedFunctions?.pool ?? {}
    updateIsolatedFunctions({ pool: { ...pool, ...updates } })
  }

  const updateFastpath = (
    updates: Partial<NonNullable<FeaturesConfig['fastpath']>>,
  ) => {
    updateConfig({ fastpath: { ...config.fastpath, ...updates } })
  }

  const updateFastpathNested = (
    key: 'auth' | 'streaming' | 'connectionPool',
    updates: Record<string, unknown>,
  ) => {
    const current =
      (config.fastpath?.[key] as Record<string, unknown> | undefined) ?? {}
    updateFastpath({ [key]: { ...current, ...updates } } as Partial<
      NonNullable<FeaturesConfig['fastpath']>
    >)
  }

  const updateFastpathCache = (
    key: 'exact' | 'semantic',
    updates: Record<string, unknown>,
  ) => {
    const cache = config.fastpath?.cache ?? {}
    const current = (cache[key] as Record<string, unknown> | undefined) ?? {}
    updateFastpath({
      cache: {
        ...cache,
        [key]: { ...current, ...updates },
      },
    })
  }

  const parseInteger = (value: string, fallback: number) => {
    const n = Number.parseInt(value, 10)
    return Number.isFinite(n) ? n : fallback
  }

  const parseFloatValue = (value: string, fallback: number) => {
    const n = Number.parseFloat(value)
    return Number.isFinite(n) ? n : fallback
  }

  const parseCsv = (value: string) => {
    return value
      .split(',')
      .map((s) => s.trim())
      .filter(Boolean)
  }

  return (
    <div className="space-y-8">
      <div className="space-y-4">
        <h4 className="text-sm font-semibold text-white">
          Gateway Runtime Toggles
        </h4>
        {FEATURE_KEYS.map((key) => {
          const metadata = FEATURES_FIELD_METADATA[key]
          const value = config[key as keyof FeaturesConfig] ?? false

          return (
            <div
              key={key}
              className="flex items-center justify-between py-2 border-b border-brand-main-600/50 last:border-0"
            >
              <div>
                <Label className="text-white">{metadata.label}</Label>
                <p className="text-sm text-brand-main-200 mt-0.5">
                  {metadata.description}
                </p>
              </div>
              <Switch
                checked={value as boolean}
                onCheckedChange={(checked) => updateBoolean(key, checked)}
              />
            </div>
          )
        })}
      </div>

      <div className="space-y-4 border border-brand-main-600/50 rounded-lg p-4 bg-brand-main-900/30">
        <h4 className="text-sm font-semibold text-white">
          Server Feature Flags
        </h4>
        <div className="grid grid-cols-2 gap-3">
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <Label className="text-white">New Load Balancer</Label>
            <Switch
              checked={config.server?.enableNewLoadBalancer ?? false}
              onCheckedChange={(checked) =>
                updateServer({ enableNewLoadBalancer: checked })
              }
            />
          </div>
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <Label className="text-white">Experimental API v2</Label>
            <Switch
              checked={config.server?.enableExperimentalApiV2 ?? false}
              onCheckedChange={(checked) =>
                updateServer({ enableExperimentalApiV2: checked })
              }
            />
          </div>
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <Label className="text-white">Debug Endpoints</Label>
            <Switch
              checked={config.server?.enableDebugEndpoints ?? false}
              onCheckedChange={(checked) =>
                updateServer({ enableDebugEndpoints: checked })
              }
            />
          </div>
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <Label className="text-white">Profiling</Label>
            <Switch
              checked={config.server?.enableProfiling ?? false}
              onCheckedChange={(checked) =>
                updateServer({ enableProfiling: checked })
              }
            />
          </div>
        </div>
      </div>

      <div className="space-y-4 border border-brand-main-600/50 rounded-lg p-4 bg-brand-main-900/30">
        <h4 className="text-sm font-semibold text-white">
          Edge Feature Distribution
        </h4>
        <div className="grid grid-cols-3 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Edge URL</Label>
            <Input
              value={config.edge?.url ?? ''}
              onChange={(e) => updateEdge({ url: e.target.value })}
              placeholder="https://features.everstack.com"
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Poll Interval</Label>
            <Input
              value={config.edge?.pollInterval ?? '60s'}
              onChange={(e) => updateEdge({ pollInterval: e.target.value })}
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Cache Directory</Label>
            <Input
              value={config.edge?.cacheDir ?? ''}
              onChange={(e) => updateEdge({ cacheDir: e.target.value })}
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
      </div>

      <div className="space-y-4 border border-brand-main-600/50 rounded-lg p-4 bg-brand-main-900/30">
        <div className="flex items-center justify-between">
          <div>
            <Label className="text-white">Enable Memory</Label>
            <p className="text-xs text-brand-main-200 mt-0.5">
              Controls `features.enable_memory`
            </p>
          </div>
          <Switch
            checked={config.enableMemory ?? false}
            onCheckedChange={(checked) =>
              updateConfig({ enableMemory: checked })
            }
          />
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Memory Backend</Label>
            <Select
              value={config.memory?.backend ?? 'pgvector'}
              onValueChange={(value) =>
                updateMemory({ ...(config.memory ?? {}), backend: value })
              }
            >
              <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-white">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="pgvector">pgvector</SelectItem>
                <SelectItem value="qdrant">qdrant</SelectItem>
                <SelectItem value="pinecone">pinecone</SelectItem>
                <SelectItem value="weaviate">weaviate</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Embedding Model</Label>
            <Input
              value={config.memory?.embeddingModels?.[0]?.model ?? ''}
              onChange={(e) => {
                const prev = config.memory?.embeddingModels ?? []
                const nextFirst = { ...(prev[0] ?? {}), model: e.target.value }
                updateMemory({
                  ...(config.memory ?? {}),
                  embeddingModels: [nextFirst, ...prev.slice(1)],
                })
              }}
              placeholder="text-embedding-3-small"
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid gap-2">
          <Label className="text-white">Embedding Dimension</Label>
          <Input
            type="number"
            value={config.memory?.embeddingModels?.[0]?.dimension ?? 1536}
            onChange={(e) => {
              const prev = config.memory?.embeddingModels ?? []
              const nextFirst = {
                ...(prev[0] ?? {}),
                dimension: parseInteger(e.target.value, 1536),
              }
              updateMemory({
                ...(config.memory ?? {}),
                embeddingModels: [nextFirst, ...prev.slice(1)],
              })
            }}
            className="bg-brand-main-700/50 border-brand-main-500 text-white"
          />
        </div>
        {config.memory?.backend === 'qdrant' && (
          <div className="grid grid-cols-2 gap-3">
            <div className="grid gap-2">
              <Label className="text-white">Qdrant Address</Label>
              <Input
                value={config.memory?.qdrant?.address ?? ''}
                onChange={(e) =>
                  updateMemoryNested('qdrant', { address: e.target.value })
                }
                placeholder="localhost:6334"
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-white">Qdrant API Key</Label>
              <Input
                value={config.memory?.qdrant?.apiKey ?? ''}
                onChange={(e) =>
                  updateMemoryNested('qdrant', { apiKey: e.target.value })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
          </div>
        )}
        {config.memory?.backend === 'pinecone' && (
          <div className="grid grid-cols-2 gap-3">
            <div className="grid gap-2">
              <Label className="text-white">Pinecone API Key</Label>
              <Input
                value={config.memory?.pinecone?.apiKey ?? ''}
                onChange={(e) =>
                  updateMemoryNested('pinecone', { apiKey: e.target.value })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-white">Pinecone Cloud</Label>
              <Input
                value={config.memory?.pinecone?.cloud ?? 'aws'}
                onChange={(e) =>
                  updateMemoryNested('pinecone', { cloud: e.target.value })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-white">Pinecone Region</Label>
              <Input
                value={config.memory?.pinecone?.region ?? 'us-east-1'}
                onChange={(e) =>
                  updateMemoryNested('pinecone', { region: e.target.value })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-white">Pinecone Environment</Label>
              <Input
                value={config.memory?.pinecone?.environment ?? ''}
                onChange={(e) =>
                  updateMemoryNested('pinecone', {
                    environment: e.target.value,
                  })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
          </div>
        )}
        {config.memory?.backend === 'weaviate' && (
          <div className="grid grid-cols-2 gap-3">
            <div className="grid gap-2">
              <Label className="text-white">Weaviate URL</Label>
              <Input
                value={config.memory?.weaviate?.url ?? ''}
                onChange={(e) =>
                  updateMemoryNested('weaviate', { url: e.target.value })
                }
                placeholder="http://localhost:8080"
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-white">Weaviate API Key</Label>
              <Input
                value={config.memory?.weaviate?.apiKey ?? ''}
                onChange={(e) =>
                  updateMemoryNested('weaviate', { apiKey: e.target.value })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
          </div>
        )}
      </div>

      <div className="space-y-4 border border-brand-main-600/50 rounded-lg p-4 bg-brand-main-900/30">
        <div className="flex items-center justify-between">
          <div>
            <Label className="text-white">FastPath</Label>
            <p className="text-xs text-brand-main-200 mt-0.5">
              Low-latency path configuration
            </p>
          </div>
          <Switch
            checked={config.fastpath?.enabled ?? false}
            onCheckedChange={(checked) => updateFastpath({ enabled: checked })}
          />
        </div>
        <div className="grid grid-cols-3 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Bloom Filter Size</Label>
            <Input
              type="number"
              value={config.fastpath?.auth?.bloomFilterSize ?? 100000}
              onChange={(e) =>
                updateFastpathNested('auth', {
                  bloomFilterSize: parseInteger(e.target.value, 100000),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Bloom FP Rate</Label>
            <Input
              type="number"
              step="0.0001"
              value={config.fastpath?.auth?.bloomFalsePositiveRate ?? 0.001}
              onChange={(e) =>
                updateFastpathNested('auth', {
                  bloomFalsePositiveRate: parseFloatValue(
                    e.target.value,
                    0.001,
                  ),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Auth Cache TTL</Label>
            <Input
              value={config.fastpath?.auth?.cacheTtl ?? '60s'}
              onChange={(e) =>
                updateFastpathNested('auth', { cacheTtl: e.target.value })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Exact Cache Enabled</Label>
            <Switch
              checked={config.fastpath?.cache?.exact?.enabled ?? true}
              onCheckedChange={(checked) =>
                updateFastpathCache('exact', { enabled: checked })
              }
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Semantic Cache Enabled</Label>
            <Switch
              checked={config.fastpath?.cache?.semantic?.enabled ?? false}
              onCheckedChange={(checked) =>
                updateFastpathCache('semantic', { enabled: checked })
              }
            />
          </div>
        </div>
        <div className="grid grid-cols-3 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Exact Cache Max Entries</Label>
            <Input
              type="number"
              value={config.fastpath?.cache?.exact?.maxEntries ?? 50000}
              onChange={(e) =>
                updateFastpathCache('exact', {
                  maxEntries: parseInteger(e.target.value, 50000),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Exact Cache TTL</Label>
            <Input
              value={config.fastpath?.cache?.exact?.ttl ?? '5m'}
              onChange={(e) =>
                updateFastpathCache('exact', { ttl: e.target.value })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Semantic Cache TTL</Label>
            <Input
              value={config.fastpath?.cache?.semantic?.ttl ?? '5m'}
              onChange={(e) =>
                updateFastpathCache('semantic', { ttl: e.target.value })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-4 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Similarity Threshold</Label>
            <Input
              type="number"
              step="0.01"
              value={
                config.fastpath?.cache?.semantic?.similarityThreshold ?? 0.35
              }
              onChange={(e) =>
                updateFastpathCache('semantic', {
                  similarityThreshold: parseFloatValue(e.target.value, 0.35),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Algorithm</Label>
            <Select
              value={config.fastpath?.cache?.semantic?.algorithm ?? 'minhash'}
              onValueChange={(value) =>
                updateFastpathCache('semantic', { algorithm: value })
              }
            >
              <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-white">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="minhash">minhash</SelectItem>
                <SelectItem value="onnx">onnx</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Num Hashes</Label>
            <Input
              type="number"
              value={config.fastpath?.cache?.semantic?.numHashes ?? 128}
              onChange={(e) =>
                updateFastpathCache('semantic', {
                  numHashes: parseInteger(e.target.value, 128),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Shingle Size</Label>
            <Input
              type="number"
              value={config.fastpath?.cache?.semantic?.shingleSize ?? 2}
              onChange={(e) =>
                updateFastpathCache('semantic', {
                  shingleSize: parseInteger(e.target.value, 2),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-3 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Streaming Buffer Size</Label>
            <Input
              type="number"
              value={config.fastpath?.streaming?.bufferSize ?? 32768}
              onChange={(e) =>
                updateFastpathNested('streaming', {
                  bufferSize: parseInteger(e.target.value, 32768),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Streaming Pool Size</Label>
            <Input
              type="number"
              value={config.fastpath?.streaming?.poolSize ?? 1024}
              onChange={(e) =>
                updateFastpathNested('streaming', {
                  poolSize: parseInteger(e.target.value, 1024),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Max Idle Per Host</Label>
            <Input
              type="number"
              value={config.fastpath?.connectionPool?.maxIdlePerHost ?? 256}
              onChange={(e) =>
                updateFastpathNested('connectionPool', {
                  maxIdlePerHost: parseInteger(e.target.value, 256),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Prewarm Connections</Label>
            <Input
              type="number"
              value={config.fastpath?.connectionPool?.prewarmConnections ?? 10}
              onChange={(e) =>
                updateFastpathNested('connectionPool', {
                  prewarmConnections: parseInteger(e.target.value, 10),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <div>
              <Label className="text-white">Prewarm On Startup</Label>
              <p className="text-xs text-brand-main-200">
                Fastpath connection pool warmup
              </p>
            </div>
            <Switch
              checked={
                config.fastpath?.connectionPool?.prewarmOnStartup ?? true
              }
              onCheckedChange={(checked) =>
                updateFastpathNested('connectionPool', {
                  prewarmOnStartup: checked,
                })
              }
            />
          </div>
        </div>
      </div>

      <div className="space-y-4 border border-brand-main-600/50 rounded-lg p-4 bg-brand-main-900/30">
        <h4 className="text-sm font-semibold text-white">Isolated Functions</h4>
        <div className="grid grid-cols-3 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Image Prefix</Label>
            <Input
              value={config.isolatedFunctions?.imagePrefix ?? ''}
              onChange={(e) =>
                updateIsolatedFunctions({ imagePrefix: e.target.value })
              }
              placeholder="ghcr.io/everstacklabs/runtime"
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Default Timeout (ms)</Label>
            <Input
              type="number"
              value={config.isolatedFunctions?.defaultTimeoutMs ?? 30000}
              onChange={(e) =>
                updateIsolatedFunctions({
                  defaultTimeoutMs: parseInteger(e.target.value, 30000),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Default Memory (MB)</Label>
            <Input
              type="number"
              value={config.isolatedFunctions?.defaultMemoryMb ?? 512}
              onChange={(e) =>
                updateIsolatedFunctions({
                  defaultMemoryMb: parseInteger(e.target.value, 512),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Docker Host</Label>
            <Input
              value={config.isolatedFunctions?.dockerHost ?? ''}
              onChange={(e) =>
                updateIsolatedFunctions({ dockerHost: e.target.value })
              }
              placeholder="unix:///var/run/docker.sock"
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <div>
              <Label className="text-white">Docker Auto Detect</Label>
              <p className="text-xs text-brand-main-200">
                Try common Docker socket paths
              </p>
            </div>
            <Switch
              checked={config.isolatedFunctions?.dockerAutoDetect ?? true}
              onCheckedChange={(checked) =>
                updateIsolatedFunctions({ dockerAutoDetect: checked })
              }
            />
          </div>
        </div>
        <div className="grid gap-2">
          <Label className="text-white">
            Docker Fallback Hosts (comma-separated)
          </Label>
          <Input
            value={(config.isolatedFunctions?.dockerFallbackHosts ?? []).join(
              ', ',
            )}
            onChange={(e) =>
              updateIsolatedFunctions({
                dockerFallbackHosts: parseCsv(e.target.value),
              })
            }
            placeholder="tcp://host.docker.internal:2375, unix:///var/run/docker.sock"
            className="bg-brand-main-700/50 border-brand-main-500 text-white"
          />
        </div>
        <div className="grid grid-cols-3 gap-3">
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <div>
              <Label className="text-white">Pool Enabled</Label>
              <p className="text-xs text-brand-main-200">
                Reuse warm containers
              </p>
            </div>
            <Switch
              checked={config.isolatedFunctions?.pool?.enabled ?? false}
              onCheckedChange={(checked) =>
                updateIsolatedPool({ enabled: checked })
              }
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Pool Min / Runtime</Label>
            <Input
              type="number"
              value={config.isolatedFunctions?.pool?.minPerRuntime ?? 1}
              onChange={(e) =>
                updateIsolatedPool({
                  minPerRuntime: parseInteger(e.target.value, 1),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Pool Max / Runtime</Label>
            <Input
              type="number"
              value={config.isolatedFunctions?.pool?.maxPerRuntime ?? 10}
              onChange={(e) =>
                updateIsolatedPool({
                  maxPerRuntime: parseInteger(e.target.value, 10),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-3 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Pool Idle Timeout (s)</Label>
            <Input
              type="number"
              value={config.isolatedFunctions?.pool?.idleTimeoutSeconds ?? 300}
              onChange={(e) =>
                updateIsolatedPool({
                  idleTimeoutSeconds: parseInteger(e.target.value, 300),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Pool Max Uses</Label>
            <Input
              type="number"
              value={config.isolatedFunctions?.pool?.maxUses ?? 100}
              onChange={(e) =>
                updateIsolatedPool({
                  maxUses: parseInteger(e.target.value, 100),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <div>
              <Label className="text-white">Pool Warmup On Start</Label>
              <p className="text-xs text-brand-main-200">
                Pre-create warm containers
              </p>
            </div>
            <Switch
              checked={config.isolatedFunctions?.pool?.warmupOnStart ?? false}
              onCheckedChange={(checked) =>
                updateIsolatedPool({ warmupOnStart: checked })
              }
            />
          </div>
        </div>
      </div>

      <div className="space-y-4 border border-brand-main-600/50 rounded-lg p-4 bg-brand-main-900/30">
        <div className="flex items-center justify-between">
          <div>
            <Label className="text-white">Sandbox</Label>
            <p className="text-xs text-brand-main-200 mt-0.5">
              Agent sandbox backend and limits
            </p>
          </div>
          <Switch
            checked={config.sandbox?.enabled ?? false}
            onCheckedChange={(checked) => updateSandbox({ enabled: checked })}
          />
        </div>
        <div className="grid grid-cols-3 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Backend</Label>
            <Select
              value={config.sandbox?.backend ?? 'docker'}
              onValueChange={(value) => updateSandbox({ backend: value })}
            >
              <SelectTrigger className="bg-brand-main-700/50 border-brand-main-500 text-white">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value="docker">docker</SelectItem>
                <SelectItem value="kubernetes">kubernetes</SelectItem>
                <SelectItem value="firecracker">firecracker</SelectItem>
              </SelectContent>
            </Select>
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Default Image</Label>
            <Input
              value={config.sandbox?.defaultImage ?? ''}
              onChange={(e) => updateSandbox({ defaultImage: e.target.value })}
              placeholder="everstack/sandbox:base"
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Max CPU</Label>
            <Input
              type="number"
              step="0.1"
              value={config.sandbox?.maxCpu ?? 4}
              onChange={(e) =>
                updateSandbox({ maxCpu: parseFloatValue(e.target.value, 4) })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-3 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Max Memory (MB)</Label>
            <Input
              type="number"
              value={config.sandbox?.maxMemoryMb ?? 4096}
              onChange={(e) =>
                updateSandbox({
                  maxMemoryMb: parseInteger(e.target.value, 4096),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Max Disk (MB)</Label>
            <Input
              type="number"
              value={config.sandbox?.maxDiskMb ?? 4096}
              onChange={(e) =>
                updateSandbox({ maxDiskMb: parseInteger(e.target.value, 4096) })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Max Timeout (s)</Label>
            <Input
              type="number"
              value={config.sandbox?.maxTimeoutSeconds ?? 3600}
              onChange={(e) =>
                updateSandbox({
                  maxTimeoutSeconds: parseInteger(e.target.value, 3600),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">
              Allowed Images (comma-separated)
            </Label>
            <Input
              value={(config.sandbox?.allowedImages ?? []).join(', ')}
              onChange={(e) =>
                updateSandbox({ allowedImages: parseCsv(e.target.value) })
              }
              placeholder="everstack/sandbox:base, ghcr.io/everstacklabs/runtime:*"
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">DNS Servers (comma-separated)</Label>
            <Input
              value={(config.sandbox?.dnsServers ?? []).join(', ')}
              onChange={(e) =>
                updateSandbox({ dnsServers: parseCsv(e.target.value) })
              }
              placeholder="1.1.1.1, 8.8.8.8"
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Default Keep-Warm Idle (s)</Label>
            <Input
              type="number"
              value={config.sandbox?.defaultKeepWarmIdleSeconds ?? 0}
              onChange={(e) =>
                updateSandbox({
                  defaultKeepWarmIdleSeconds: parseInteger(e.target.value, 0),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Max Concurrent Creates</Label>
            <Input
              type="number"
              value={config.sandbox?.maxConcurrentCreates ?? 0}
              onChange={(e) =>
                updateSandbox({
                  maxConcurrentCreates: parseInteger(e.target.value, 0),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-3 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Docker Host</Label>
            <Input
              value={config.sandbox?.docker?.host ?? ''}
              onChange={(e) =>
                updateSandboxNested('docker', { host: e.target.value })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <Label className="text-white">Docker Auto Pull</Label>
            <Switch
              checked={config.sandbox?.docker?.autoPull ?? true}
              onCheckedChange={(checked) =>
                updateSandboxNested('docker', { autoPull: checked })
              }
            />
          </div>
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <Label className="text-white">Docker Auto Build</Label>
            <Switch
              checked={config.sandbox?.docker?.autoBuild ?? true}
              onCheckedChange={(checked) =>
                updateSandboxNested('docker', { autoBuild: checked })
              }
            />
          </div>
        </div>
        <div className="grid grid-cols-4 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">K8s Namespace</Label>
            <Input
              value={config.sandbox?.kubernetes?.namespace ?? ''}
              onChange={(e) =>
                updateSandboxNested('kubernetes', { namespace: e.target.value })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Image Pull Policy</Label>
            <Input
              value={config.sandbox?.kubernetes?.imagePullPolicy ?? ''}
              onChange={(e) =>
                updateSandboxNested('kubernetes', {
                  imagePullPolicy: e.target.value,
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Service Account</Label>
            <Input
              value={config.sandbox?.kubernetes?.serviceAccount ?? ''}
              onChange={(e) =>
                updateSandboxNested('kubernetes', {
                  serviceAccount: e.target.value,
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Kubeconfig</Label>
            <Input
              value={config.sandbox?.kubernetes?.kubeconfig ?? ''}
              onChange={(e) =>
                updateSandboxNested('kubernetes', {
                  kubeconfig: e.target.value,
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid gap-2">
          <Label className="text-white">
            K8s Node Selector (key=value, comma-separated)
          </Label>
          <Input
            value={Object.entries(
              config.sandbox?.kubernetes?.nodeSelector ?? {},
            )
              .map(([k, v]) => `${k}=${v}`)
              .join(', ')}
            onChange={(e) => {
              const entries = parseCsv(e.target.value)
              const nodeSelector = entries.reduce<Record<string, string>>(
                (acc, item) => {
                  const [k, ...rest] = item.split('=')
                  if (!k) return acc
                  const key = k.trim()
                  const value = rest.join('=').trim()
                  if (key && value) acc[key] = value
                  return acc
                },
                {},
              )
              updateSandboxNested('kubernetes', { nodeSelector })
            }}
            placeholder="kubernetes.io/os=linux, node-type=general"
            className="bg-brand-main-700/50 border-brand-main-500 text-white"
          />
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">SSH Listen Addr</Label>
            <Input
              value={config.sandbox?.ssh?.listenAddr ?? ''}
              onChange={(e) =>
                updateSandboxNested('ssh', { listenAddr: e.target.value })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">SSH Host</Label>
            <Input
              value={config.sandbox?.ssh?.host ?? ''}
              onChange={(e) =>
                updateSandboxNested('ssh', { host: e.target.value })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-4 gap-3">
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <Label className="text-white">Port Exposure</Label>
            <Switch
              checked={config.sandbox?.portExposure?.enabled ?? false}
              onCheckedChange={(checked) =>
                updateSandboxNested('portExposure', { enabled: checked })
              }
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Base Domain</Label>
            <Input
              value={config.sandbox?.portExposure?.baseDomain ?? ''}
              onChange={(e) =>
                updateSandboxNested('portExposure', {
                  baseDomain: e.target.value,
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Proxy Listen Addr</Label>
            <Input
              value={config.sandbox?.portExposure?.listenAddr ?? ''}
              onChange={(e) =>
                updateSandboxNested('portExposure', {
                  listenAddr: e.target.value,
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Max Ports / Sandbox</Label>
            <Input
              type="number"
              value={config.sandbox?.portExposure?.maxPortsPerSandbox ?? 5}
              onChange={(e) =>
                updateSandboxNested('portExposure', {
                  maxPortsPerSandbox: parseInteger(e.target.value, 5),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="grid grid-cols-2 gap-3">
          <div className="grid gap-2">
            <Label className="text-white">Port Request Timeout (s)</Label>
            <Input
              type="number"
              value={config.sandbox?.portExposure?.requestTimeoutSeconds ?? 120}
              onChange={(e) =>
                updateSandboxNested('portExposure', {
                  requestTimeoutSeconds: parseInteger(e.target.value, 120),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Port Max Request Body (MB)</Label>
            <Input
              type="number"
              value={config.sandbox?.portExposure?.maxRequestBodyMb ?? 50}
              onChange={(e) =>
                updateSandboxNested('portExposure', {
                  maxRequestBodyMb: parseInteger(e.target.value, 50),
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="space-y-3 border border-brand-main-600/50 rounded-md p-3">
          <h5 className="text-xs font-semibold text-brand-main-100 uppercase tracking-wide">
            Port Exposure TLS
          </h5>
          <div className="grid grid-cols-2 gap-3">
            <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
              <Label className="text-white">TLS Enabled</Label>
              <Switch
                checked={config.sandbox?.portExposure?.tls?.enabled ?? false}
                onCheckedChange={(checked) =>
                  updateSandboxPortExposureNested('tls', { enabled: checked })
                }
              />
            </div>
            <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
              <Label className="text-white">Autocert</Label>
              <Switch
                checked={config.sandbox?.portExposure?.tls?.autocert ?? false}
                onCheckedChange={(checked) =>
                  updateSandboxPortExposureNested('tls', { autocert: checked })
                }
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-white">Cert Path</Label>
              <Input
                value={config.sandbox?.portExposure?.tls?.certPath ?? ''}
                onChange={(e) =>
                  updateSandboxPortExposureNested('tls', {
                    certPath: e.target.value,
                  })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-white">Key Path</Label>
              <Input
                value={config.sandbox?.portExposure?.tls?.keyPath ?? ''}
                onChange={(e) =>
                  updateSandboxPortExposureNested('tls', {
                    keyPath: e.target.value,
                  })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
          </div>
          <div className="grid gap-2">
            <Label className="text-white">Autocert Directory</Label>
            <Input
              value={config.sandbox?.portExposure?.tls?.autocertDir ?? ''}
              onChange={(e) =>
                updateSandboxPortExposureNested('tls', {
                  autocertDir: e.target.value,
                })
              }
              className="bg-brand-main-700/50 border-brand-main-500 text-white"
            />
          </div>
        </div>
        <div className="space-y-3 border border-brand-main-600/50 rounded-md p-3">
          <h5 className="text-xs font-semibold text-brand-main-100 uppercase tracking-wide">
            Port Exposure CORS
          </h5>
          <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
            <Label className="text-white">CORS Enabled</Label>
            <Switch
              checked={config.sandbox?.portExposure?.cors?.enabled ?? true}
              onCheckedChange={(checked) =>
                updateSandboxPortExposureNested('cors', { enabled: checked })
              }
            />
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div className="grid gap-2">
              <Label className="text-white">
                Allowed Origins (comma-separated)
              </Label>
              <Input
                value={(
                  config.sandbox?.portExposure?.cors?.allowedOrigins ?? []
                ).join(', ')}
                onChange={(e) =>
                  updateSandboxPortExposureNested('cors', {
                    allowedOrigins: parseCsv(e.target.value),
                  })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-white">
                Allowed Methods (comma-separated)
              </Label>
              <Input
                value={(
                  config.sandbox?.portExposure?.cors?.allowedMethods ?? []
                ).join(', ')}
                onChange={(e) =>
                  updateSandboxPortExposureNested('cors', {
                    allowedMethods: parseCsv(e.target.value),
                  })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
          </div>
          <div className="grid grid-cols-2 gap-3">
            <div className="grid gap-2">
              <Label className="text-white">
                Allowed Headers (comma-separated)
              </Label>
              <Input
                value={(
                  config.sandbox?.portExposure?.cors?.allowedHeaders ?? []
                ).join(', ')}
                onChange={(e) =>
                  updateSandboxPortExposureNested('cors', {
                    allowedHeaders: parseCsv(e.target.value),
                  })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
            <div className="grid gap-2">
              <Label className="text-white">CORS Max Age (s)</Label>
              <Input
                type="number"
                value={
                  config.sandbox?.portExposure?.cors?.maxAgeSeconds ?? 3600
                }
                onChange={(e) =>
                  updateSandboxPortExposureNested('cors', {
                    maxAgeSeconds: parseInteger(e.target.value, 3600),
                  })
                }
                className="bg-brand-main-700/50 border-brand-main-500 text-white"
              />
            </div>
          </div>
        </div>
        {config.sandbox?.backend === 'firecracker' && (
          <div className="space-y-3 border border-brand-main-600/50 rounded-md p-3">
            <h5 className="text-xs font-semibold text-brand-main-100 uppercase tracking-wide">
              Firecracker Backend
            </h5>
            <div className="grid grid-cols-2 gap-3">
              <div className="grid gap-2">
                <Label className="text-white">Binary Path</Label>
                <Input
                  value={config.sandbox?.firecracker?.binaryPath ?? ''}
                  onChange={(e) =>
                    updateSandboxNested('firecracker', {
                      binaryPath: e.target.value,
                    })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </div>
              <div className="grid gap-2">
                <Label className="text-white">Kernel Path</Label>
                <Input
                  value={config.sandbox?.firecracker?.kernelPath ?? ''}
                  onChange={(e) =>
                    updateSandboxNested('firecracker', {
                      kernelPath: e.target.value,
                    })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </div>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="grid gap-2">
                <Label className="text-white">Rootfs Dir</Label>
                <Input
                  value={config.sandbox?.firecracker?.rootfsDir ?? ''}
                  onChange={(e) =>
                    updateSandboxNested('firecracker', {
                      rootfsDir: e.target.value,
                    })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </div>
              <div className="grid gap-2">
                <Label className="text-white">Work Dir</Label>
                <Input
                  value={config.sandbox?.firecracker?.workDir ?? ''}
                  onChange={(e) =>
                    updateSandboxNested('firecracker', {
                      workDir: e.target.value,
                    })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </div>
            </div>
            <div className="grid grid-cols-4 gap-3">
              <div className="grid gap-2">
                <Label className="text-white">Pool Min</Label>
                <Input
                  type="number"
                  value={config.sandbox?.firecracker?.poolMinSize ?? 0}
                  onChange={(e) =>
                    updateSandboxNested('firecracker', {
                      poolMinSize: parseInteger(e.target.value, 0),
                    })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </div>
              <div className="grid gap-2">
                <Label className="text-white">Pool Max</Label>
                <Input
                  type="number"
                  value={config.sandbox?.firecracker?.poolMaxSize ?? 0}
                  onChange={(e) =>
                    updateSandboxNested('firecracker', {
                      poolMaxSize: parseInteger(e.target.value, 0),
                    })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </div>
              <div className="grid gap-2">
                <Label className="text-white">Pool Max Total</Label>
                <Input
                  type="number"
                  value={config.sandbox?.firecracker?.poolMaxTotal ?? 0}
                  onChange={(e) =>
                    updateSandboxNested('firecracker', {
                      poolMaxTotal: parseInteger(e.target.value, 0),
                    })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </div>
              <div className="grid gap-2">
                <Label className="text-white">Replenish Batch</Label>
                <Input
                  type="number"
                  value={config.sandbox?.firecracker?.replenishBatch ?? 0}
                  onChange={(e) =>
                    updateSandboxNested('firecracker', {
                      replenishBatch: parseInteger(e.target.value, 0),
                    })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </div>
            </div>
            <div className="grid grid-cols-2 gap-3">
              <div className="grid gap-2">
                <Label className="text-white">Replenish Interval (ms)</Label>
                <Input
                  type="number"
                  value={config.sandbox?.firecracker?.replenishIntervalMs ?? 0}
                  onChange={(e) =>
                    updateSandboxNested('firecracker', {
                      replenishIntervalMs: parseInteger(e.target.value, 0),
                    })
                  }
                  className="bg-brand-main-700/50 border-brand-main-500 text-white"
                />
              </div>
              <div className="flex items-center justify-between border border-brand-main-600/50 rounded-md px-3 py-2">
                <Label className="text-white">Warmup On Start</Label>
                <Switch
                  checked={config.sandbox?.firecracker?.warmupOnStart ?? false}
                  onCheckedChange={(checked) =>
                    updateSandboxNested('firecracker', {
                      warmupOnStart: checked,
                    })
                  }
                />
              </div>
            </div>
          </div>
        )}
      </div>

      <div className="flex items-center justify-between border border-brand-main-600/50 rounded-lg p-4 bg-brand-main-900/30">
        <div>
          <Label className="text-white">MCP Gateway</Label>
          <p className="text-xs text-brand-main-200 mt-0.5">
            Enable Model Context Protocol gateway support
          </p>
        </div>
        <Switch
          checked={config.mcpGateway?.enabled ?? false}
          onCheckedChange={(checked) =>
            updateConfig({ mcpGateway: { enabled: checked } })
          }
        />
      </div>
    </div>
  )
}
