import { createFileRoute } from '@tanstack/react-router'
import { useEffect, useCallback } from 'react'
import yaml from 'js-yaml'
import { Tabs, TabsContent, TabsList, TabsTrigger, Loader, Alert, AlertDescription } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { useRuntimeConfigSection } from '@/hooks/gateway/use-runtime-config'
import { CONFIG_SECTION_LABELS, type ConfigSectionName } from '@/server/gateway-config'
import {
  ConfigSectionWrapper,
  RateLimitForm,
  LoadBalancerForm,
  FeaturesForm,
  CacheForm,
  TelemetryForm,
  CORSForm,
  type RateLimitConfig,
  type LoadBalancerConfig,
  type FeaturesConfig,
  type CacheConfig,
  type TelemetryConfig,
  type CORSConfig,
} from '@/components/gateway/config'
import {
  useGatewayConfigActions,
  useSectionStates,
  useActiveSection,
} from '@/stores/gateway-config-store'

// Key transformation utilities for YAML (snake_case) <-> Config (camelCase)
function snakeToCamel(str: string): string {
  return str.replace(/_([a-z])/g, (_, letter) => letter.toUpperCase())
}

function camelToSnake(str: string): string {
  return str.replace(/[A-Z]/g, (letter) => `_${letter.toLowerCase()}`)
}

function transformKeys<T>(obj: unknown, transformer: (key: string) => string): T {
  if (obj === null || obj === undefined) return obj as T
  if (Array.isArray(obj)) {
    return obj.map((item) => transformKeys(item, transformer)) as T
  }
  if (typeof obj === 'object') {
    const result: Record<string, unknown> = {}
    for (const [key, value] of Object.entries(obj)) {
      result[transformer(key)] = transformKeys(value, transformer)
    }
    return result as T
  }
  return obj as T
}

function yamlToConfig<T>(parsed: unknown): T {
  return transformKeys<T>(parsed, snakeToCamel)
}

function configToYaml<T>(config: T): T {
  return transformKeys<T>(config, camelToSnake)
}

export const Route = createFileRoute('/gateway/config')({
  component: GatewayConfigPage,
})

const SECTION_ICONS: Record<ConfigSectionName, string> = {
  rate_limit: 'mdi:speedometer',
  load_balancer: 'mdi:scale-balance',
  features: 'mdi:toggle-switch',
  cache: 'mdi:database',
  telemetry: 'mdi:chart-timeline',
  cors: 'mdi:web',
}

type SectionConfig = {
  rate_limit: RateLimitConfig
  load_balancer: LoadBalancerConfig
  features: FeaturesConfig
  cache: CacheConfig
  telemetry: TelemetryConfig
  cors: CORSConfig
}

function ConfigSection<T extends ConfigSectionName>({
  section,
}: {
  section: T
}) {
  const { data, isLoading, error } = useRuntimeConfigSection(section)
  const sectionStates = useSectionStates()
  const {
    setSectionConfig,
    setSectionYAML,
    setSectionInitialized,
    setSectionHasChanges,
  } = useGatewayConfigActions()

  // Get stored state for this section
  const storedState = sectionStates[section]

  // Derive local state from store - this ensures we always show what's in the store
  const localConfig = storedState.config as SectionConfig[T] | null
  const localYAML = storedState.yaml

  // Initialize from API data only once per section
  useEffect(() => {
    // Skip if we've already initialized this section
    if (storedState.isInitialized) return

    // Skip if data hasn't loaded yet
    if (!data?.config && !data?.yamlContent) return

    if (data?.config) {
      const configObj = data.config as unknown
      const typedConfig = configObj as SectionConfig[T]
      setSectionConfig(section, typedConfig as unknown as Record<string, unknown>)
    }
    if (data?.yamlContent) {
      setSectionYAML(section, data.yamlContent)
    }

    setSectionInitialized(section, true)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data, section, storedState.isInitialized])

  const handleConfigChange = useCallback((newConfig: SectionConfig[T]) => {
    setSectionConfig(section, newConfig as unknown as Record<string, unknown>)
    setSectionHasChanges(section, true)

    // Sync form changes to YAML (convert camelCase to snake_case)
    try {
      const snakeCaseConfig = configToYaml(newConfig)
      const yamlString = yaml.dump(snakeCaseConfig, { indent: 2, lineWidth: -1 })
      setSectionYAML(section, yamlString)
    } catch {
      // Failed to convert to YAML, ignore
    }
  }, [section, setSectionConfig, setSectionHasChanges, setSectionYAML])

  const handleYAMLChange = useCallback((yamlString: string) => {
    setSectionYAML(section, yamlString)
    setSectionHasChanges(section, true)

    // Try to parse YAML and sync to form config (convert snake_case to camelCase)
    try {
      const parsed = yaml.load(yamlString)
      if (parsed && typeof parsed === 'object') {
        const camelCaseConfig = yamlToConfig<SectionConfig[T]>(parsed)
        setSectionConfig(section, camelCaseConfig as unknown as Record<string, unknown>)
      }
    } catch {
      // YAML is invalid, don't update config - user is still editing
    }
  }, [section, setSectionYAML, setSectionHasChanges, setSectionConfig])

  if (isLoading) {
    return (
      <div className="flex items-center justify-center h-48">
        <Loader loaderText="Loading configuration..." />
      </div>
    )
  }

  if (error) {
    return (
      <div className="flex items-center justify-center h-48 text-red-400">
        <Iconify.Icon icon="mdi:alert-circle" className="h-5 w-5 mr-2" />
        Failed to load configuration
      </div>
    )
  }

  if (!localConfig) {
    return null
  }

  const renderForm = () => {
    switch (section) {
      case 'rate_limit':
        return (
          <RateLimitForm
            config={localConfig as RateLimitConfig}
            onChange={(config) => handleConfigChange(config as SectionConfig[T])}
          />
        )
      case 'load_balancer':
        return (
          <LoadBalancerForm
            config={localConfig as LoadBalancerConfig}
            onChange={(config) => handleConfigChange(config as SectionConfig[T])}
          />
        )
      case 'features':
        return (
          <FeaturesForm
            config={localConfig as FeaturesConfig}
            onChange={(config) => handleConfigChange(config as SectionConfig[T])}
          />
        )
      case 'cache':
        return (
          <CacheForm
            config={localConfig as CacheConfig}
            onChange={(config) => handleConfigChange(config as SectionConfig[T])}
          />
        )
      case 'telemetry':
        return (
          <TelemetryForm
            config={localConfig as TelemetryConfig}
            onChange={(config) => handleConfigChange(config as SectionConfig[T])}
          />
        )
      case 'cors':
        return (
          <CORSForm
            config={localConfig as CORSConfig}
            onChange={(config) => handleConfigChange(config as SectionConfig[T])}
          />
        )
      default:
        return null
    }
  }

  return (
    <ConfigSectionWrapper
      title={CONFIG_SECTION_LABELS[section]}
      description={getSectionDescription(section)}
      section={section}
      yamlContent={localYAML}
      onYAMLChange={handleYAMLChange}
    >
      {renderForm()}
    </ConfigSectionWrapper>
  )
}

function getSectionDescription(section: ConfigSectionName): string {
  switch (section) {
    case 'rate_limit':
      return 'Control the rate of incoming requests to prevent abuse'
    case 'load_balancer':
      return 'Configure how requests are distributed across providers'
    case 'features':
      return 'Enable or disable gateway capabilities'
    case 'cache':
      return 'Configure response caching to reduce API costs'
    case 'telemetry':
      return 'Configure OpenTelemetry tracing and metrics'
    case 'cors':
      return 'Configure Cross-Origin Resource Sharing policies'
    default:
      return ''
  }
}

function GatewayConfigPage() {
  const activeSection = useActiveSection()
  const sectionStates = useSectionStates()
  const { setActiveSection } = useGatewayConfigActions()

  return (
    <div className="flex flex-col w-full px-6 py-6 max-w-5xl mx-auto">
      <Alert className="mb-6 bg-brand-secondary-700/20 border-brand-secondary-600/40 text-brand-secondary-300">
        <Iconify.Icon icon="mdi:information" className="h-4 w-4 text-brand-secondary-300" />
        <AlertDescription className="text-brand-secondary-300">
          {/* TODO: Update when we have internationalization */}
          <strong className="font-semibold">Important:</strong> Server configurations must be defined in the configuration YAML provided via the CLI.
          The form fields are for convenience only and automatically reflect these settings, but the CLI-provided YAML is the source of truth.
        </AlertDescription>
      </Alert>
      <Tabs
        value={activeSection}
        onValueChange={(value) => setActiveSection(value as ConfigSectionName)}
        className="w-full"
      >
        <TabsList className="w-full justify-start bg-brand-main-800/50 border border-brand-main-600 rounded-lg p-1 mb-6 flex-wrap h-auto gap-1">
          {(Object.keys(CONFIG_SECTION_LABELS) as ConfigSectionName[]).map((section) => (
            <TabsTrigger
              key={section}
              value={section}
              className="relative flex items-center gap-2 data-[state=active]:bg-brand-secondary-600/20 data-[state=active]:text-brand-secondary-300 data-[state=active]:border-brand-secondary-500/30 text-brand-secondary-100 hover:text-white transition-colors py-1"
            >
              <Iconify.Icon icon={SECTION_ICONS[section]} className="h-1 w-1 -mr-0.5" />
              {CONFIG_SECTION_LABELS[section]}
              {sectionStates[section].hasChanges && (
                <Iconify.Icon icon="ph:dot-outline" className="absolute top-0 right-0 h-5 w-5 text-brand-secondary-400" />
              )}
            </TabsTrigger>
          ))}
        </TabsList>

        {(Object.keys(CONFIG_SECTION_LABELS) as ConfigSectionName[]).map((section) => (
          <TabsContent key={section} value={section} className="mt-0">
            <ConfigSection section={section} />
          </TabsContent>
        ))}
      </Tabs>
    </div>
  )
}
