import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { createFileRoute } from '@tanstack/react-router'
import { useEffect, useCallback } from 'react'
import yaml from 'js-yaml'
import { z } from 'zod'
import { SkelRows } from '@everstack/ui/rows'
import { Iconify } from '@everstack/ui/icons'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageViews } from '@/components/layout/shell/page-views'
import { GatewayConfigSaveActions } from './-config-save-actions'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'
import { useRuntimeConfigSection } from '@/hooks/gateway/use-runtime-config'
import { useAuthMode } from '@/hooks/auth/use-auth'
import {
  CONFIG_SECTIONS,
  CONFIG_SECTION_LABELS,
  type ConfigSectionName,
} from '@/server/gateway-config'
import {
  ConfigSectionWrapper,
  RateLimitForm,
  LoadBalancerForm,
  FeaturesForm,
  AgentsForm,
  FunctionsForm,
  McpGatewayForm,
  SandboxForm,
  CacheForm,
  FastpathForm,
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
} from '@/stores/gateway-config-store'

// Key transformation utilities for YAML (snake_case) <-> Config (camelCase)
function snakeToCamel(str: string): string {
  return str.replace(/_([a-z])/g, (_, letter) => letter.toUpperCase())
}

function camelToSnake(str: string): string {
  return str.replace(/[A-Z]/g, (letter) => `_${letter.toLowerCase()}`)
}

function transformKeys<T>(
  obj: unknown,
  transformer: (key: string) => string,
): T {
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

const configSearchSchema = z.object({
  tab: z.enum(CONFIG_SECTIONS as [ConfigSectionName, ...ConfigSectionName[]]).optional().catch(undefined),
})

const MEMORY_KEYS = ['tab'] as const

export const Route = createFileRoute('/gateway/config')({
  component: GatewayConfigPage,
  validateSearch: configSearchSchema,
  beforeLoad: restorePageMemory('gateway-config', MEMORY_KEYS, (s) => configSearchSchema.safeParse(s).success),
})

// Sections that have a dedicated nav surface elsewhere or are not yet
// configurable from this page. Filtered out of the tab list below.
// MCP gateway is managed under its own /mcp section in the sidebar.
const HIDDEN_SECTIONS_BASE = new Set<ConfigSectionName>(['mcp_gateway'])

// Sections that have no effect for managed-cloud tenants and would only
// mislead them. Sandbox backend is picked once at gateway pod boot from
// EVS_SANDBOX_BACKEND (set in our helm values to firecracker-agent for
// every cloud pod); there is no per-tenant override path. Showing the
// tab lets a tenant click around resource limits and ports that nothing
// reads, then hit Save and assume it took effect.
const HIDDEN_SECTIONS_CLOUD = new Set<ConfigSectionName>([
  ...HIDDEN_SECTIONS_BASE,
  'sandbox',
])

// Maps UI section names to their backend API section names.
// These tabs are UI-only splits that read/write the same `features` backend section.
const SECTION_API_MAP: Partial<Record<ConfigSectionName, ConfigSectionName>> = {
  agents: 'features',
  functions: 'features',
  mcp_gateway: 'features',
  sandbox: 'features',
  fastpath: 'features',
}

type SectionConfig = {
  rate_limit: RateLimitConfig
  load_balancer: LoadBalancerConfig
  features: FeaturesConfig
  agents: FeaturesConfig
  functions: FeaturesConfig
  mcp_gateway: FeaturesConfig
  sandbox: FeaturesConfig
  cache: CacheConfig
  fastpath: FeaturesConfig
  telemetry: TelemetryConfig
  cors: CORSConfig
}

function ConfigSection<T extends ConfigSectionName>({
  section,
}: {
  section: T
}) {
  const apiSection = SECTION_API_MAP[section] ?? section
  const { data, isLoading, error } = useRuntimeConfigSection(apiSection)
  // Cloud instances bill every inference attempt to the organization's
  // credit; the load balancer form says so. Unknown mode shows nothing.
  const { data: authMode } = useAuthMode()
  const billedAttempts = authMode?.mode === 'cloud'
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
      setSectionConfig(
        section,
        typedConfig as unknown as Record<string, unknown>,
      )
    }
    if (data?.yamlContent) {
      setSectionYAML(section, data.yamlContent)
    }

    setSectionInitialized(section, true)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data, section, storedState.isInitialized])

  const handleConfigChange = useCallback(
    (newConfig: SectionConfig[T]) => {
      setSectionConfig(section, newConfig as unknown as Record<string, unknown>)
      setSectionHasChanges(section, true)

      // Sync form changes to YAML (convert camelCase to snake_case)
      try {
        const snakeCaseConfig = configToYaml(newConfig)
        const yamlString = yaml.dump(snakeCaseConfig, {
          indent: 2,
          lineWidth: -1,
        })
        setSectionYAML(section, yamlString)
      } catch {
        // Failed to convert to YAML, ignore
      }
    },
    [section, setSectionConfig, setSectionHasChanges, setSectionYAML],
  )

  const handleYAMLChange = useCallback(
    (yamlString: string) => {
      setSectionYAML(section, yamlString)
      setSectionHasChanges(section, true)

      // Try to parse YAML and sync to form config (convert snake_case to camelCase)
      try {
        const parsed = yaml.load(yamlString)
        if (parsed && typeof parsed === 'object') {
          const camelCaseConfig = yamlToConfig<SectionConfig[T]>(parsed)
          setSectionConfig(
            section,
            camelCaseConfig as unknown as Record<string, unknown>,
          )
        }
      } catch {
        // YAML is invalid, don't update config - user is still editing
      }
    },
    [section, setSectionYAML, setSectionHasChanges, setSectionConfig],
  )

  if (isLoading) {
    return <SkelRows count={3} label="Loading configuration" lines={2} trail="icon" />
  }

  if (error) {
    return (
      <div className="flex items-center gap-2 px-1 py-4 text-sm text-danger">
        <Iconify.Icon icon="lucide:triangle-alert" className="size-4" />
        Could not load this section&apos;s configuration.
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
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'load_balancer':
        return (
          <LoadBalancerForm
            config={localConfig as LoadBalancerConfig}
            billedAttempts={billedAttempts}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'features':
        return (
          <FeaturesForm
            config={localConfig as FeaturesConfig}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'agents':
        return (
          <AgentsForm
            config={localConfig as FeaturesConfig}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'functions':
        return (
          <FunctionsForm
            config={localConfig as FeaturesConfig}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'mcp_gateway':
        return (
          <McpGatewayForm
            config={localConfig as FeaturesConfig}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'sandbox':
        return (
          <SandboxForm
            config={localConfig as FeaturesConfig}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'cache':
        return (
          <CacheForm
            config={localConfig as CacheConfig}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'fastpath':
        return (
          <FastpathForm
            config={localConfig as FeaturesConfig}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'telemetry':
        return (
          <TelemetryForm
            config={localConfig as TelemetryConfig}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
          />
        )
      case 'cors':
        return (
          <CORSForm
            config={localConfig as CORSConfig}
            onChange={(config) =>
              handleConfigChange(config as SectionConfig[T])
            }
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
      return 'Configure gateway runtime toggles, server flags, edge distribution, and fastpath'
    case 'agents':
      return 'Configure agent capabilities and memory backend'
    case 'functions':
      return 'Configure container-based isolated function execution and warm pooling'
    case 'mcp_gateway':
      return 'Configure Model Context Protocol gateway support'
    case 'sandbox':
      return 'Configure agent sandbox backends, resource limits, and port exposure'
    case 'cache':
      return 'Configure response caching to reduce API costs'
    case 'fastpath':
      return 'Configure low-latency request path with auth caching, exact/semantic response caching, and connection pooling'
    case 'telemetry':
      return 'Forwarding traces and logs to your own collector. Coming soon.'
    case 'cors':
      return 'Configure Cross-Origin Resource Sharing policies'
    default:
      return ''
  }
}

function GatewayConfigPage() {
  const search = Route.useSearch()
  const tab: ConfigSectionName = search.tab ?? 'rate_limit'
  const navigate = Route.useNavigate()
  const sectionStates = useSectionStates()
  const { data: authMode } = useAuthMode()
  const isSelfHosted = authMode?.mode === 'self_hosted'
  const hiddenSections = isSelfHosted ? HIDDEN_SECTIONS_BASE : HIDDEN_SECTIONS_CLOUD
  useRememberPage('gateway-config', { tab: search.tab }, MEMORY_KEYS)

  // Bookmarked/external links to a now-hidden tab (e.g. ?tab=sandbox in
  // cloud) would render a blank pane. Redirect once to the default tab.
  useEffect(() => {
    if (hiddenSections.has(tab)) {
      navigate({
        search: (prev) => ({ ...prev, tab: 'rate_limit' as ConfigSectionName }),
        replace: true,
      })
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [tab, hiddenSections])

  // The sections scroll on a narrow row; keep the open one in sight, also
  // when the page opens on a section past the edge. The row is portalled
  // into the shell, so on a first load it can mount a few frames later.
  useEffect(() => {
    let frame = 0
    let tries = 0
    const reveal = () => {
      const el = document.getElementById(`config-section-${tab}`)
      if (el) el.scrollIntoView({ block: 'nearest', inline: 'nearest' })
      else if (tries++ < 30) frame = requestAnimationFrame(reveal)
    }
    reveal()
    return () => cancelAnimationFrame(frame)
  }, [tab])

  const sections = (Object.keys(CONFIG_SECTION_LABELS) as ConfigSectionName[]).filter(
    (s) => !hiddenSections.has(s),
  )

  return (
    <div className="flex w-full flex-col">
      <PageToolbar>
        <PageViews<ConfigSectionName>
          label="Configuration sections"
          value={tab}
          onChange={(value) => navigate({ search: (prev) => ({ ...prev, tab: value }), replace: true })}
          // Ten sections outgrow the row beside Save; they scroll rather than wrap.
          className="min-w-0 overflow-x-auto scrollbar-hide"
          idPrefix="config-section"
          tabs={sections.map((section) => ({
            key: section,
            label: (
              <>
                {CONFIG_SECTION_LABELS[section]}
                {sectionStates[section].hasChanges && (
                  <>
                    <span aria-hidden className="size-1.5 self-center rounded-full bg-warning-solid" />
                    <span className="sr-only">(modified)</span>
                  </>
                )}
              </>
            ),
          }))}
        />

      </PageToolbar>
      <PageTabsTrailing><GatewayConfigSaveActions /></PageTabsTrailing>

      {isSelfHosted && (
        <p className="flex items-start gap-2 px-4 py-2 text-xs text-brand-main-300 es-rule-b">
          <Iconify.Icon icon="lucide:info" className="mt-px size-3.5 shrink-0 text-brand-main-400" />
          <span>
            <strong className="font-medium text-brand-main-100">CLI YAML stays the source of truth on self-hosted gateways.</strong>{' '}
            Changes made here are overridden by the CLI configuration on restart.
          </span>
        </p>
      )}

      <div className="p-4">
        {/* Every section stays mounted, so unsaved edits survive switching. */}
        {sections.map((section) => (
          <div
            key={section}
            role="tabpanel"
            aria-labelledby={`config-section-${section}`}
            hidden={section !== tab}
          >
            <ConfigSection section={section} />
          </div>
        ))}
      </div>
    </div>
  )
}
