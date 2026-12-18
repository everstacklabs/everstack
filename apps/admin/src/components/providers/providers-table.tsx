import { Button } from '@everstack/ui/components'
import { ChevronRight } from 'lucide-react'
import { OverflowMenu } from '@/components/layout/shell/toolbar-controls'
import { replayMask } from '@/lib/replay-privacy'
import type { ProviderStatus } from '@/server/providers'
import { catalogMatches } from './catalog-search'
import { ProviderDisplay } from './provider-icon'

export type ProviderView = 'connection' | 'models' | 'parameters'

interface ProvidersTableProps {
    query?: string
    providers: ProviderStatus[]
    onConfigure: (name: string, view: ProviderView) => void
    onToggle: (name: string, active: boolean) => void
    onDelete: (name: string) => void
    onToggleDefault: (name: string, makeDefault: boolean) => void
    isConfiguredTable?: boolean
    busy?: boolean
    canUnsetDefault?: boolean
    filtered?: boolean
}

export function providerHost(url = '') {
    // A custom endpoint can include credentials or query parameters. Only display its hostname.
    try {
        return new URL(url).host
    } catch {
        return ''
    }
}

const sub = 'mt-0.5 block truncate text-xs font-normal text-brand-main-300'
const heading = 'text-xs font-medium text-brand-main-300'

export function ProvidersTable({
    providers,
    query = '',
    onConfigure,
    onToggle,
    onDelete,
    onToggleDefault,
    isConfiguredTable,
    busy,
    canUnsetDefault,
    filtered,
}: ProvidersTableProps) {
    const enabled = providers.filter((p) => p.isActive)
    const fallback = enabled.find((p) => p.configuration?.customSettings.default === 'true')
    const groups = isConfiguredTable
        ? [
              { label: 'Enabled', items: enabled },
              { label: 'Disabled', items: providers.filter((p) => !p.isActive) },
          ]
        : [{ label: '', items: providers }]

    return (
        <div {...replayMask}>
            <div className="es-rule-b flex items-center justify-between gap-3 px-4 py-4 text-sm text-brand-main-100">
                {query ? (
                    <span>
                        {providers.length} {providers.length === 1 ? 'provider matches' : 'providers match'} “{query}”.
                    </span>
                ) : filtered ? (
                    <span>
                        {providers.length} {providers.length === 1 ? 'provider matches' : 'providers match'} this
                        filter.
                    </span>
                ) : isConfiguredTable ? (
                    <span>
                        {enabled.length} {enabled.length === 1 ? 'provider' : 'providers'} enabled.
                        {fallback && <> {fallback.catalog?.displayName} is the default.</>}
                    </span>
                ) : (
                    <span>Choose a provider or search for a model to see who offers it.</span>
                )}
            </div>
            {groups.map(
                ({ label, items }) =>
                    items.length > 0 && (
                        <section key={label}>
                            {label && (
                                <h3 className={heading + ' px-4 pt-5 pb-2'}>
                                    {label} <span className="ml-1.5 tabular-nums">{items.length}</span>
                                </h3>
                            )}
                            {items.map((p) => {
                                const { catalog, configuration: config } = p
                                if (!catalog) return null
                                const name = catalog.name
                                const isDefault = config?.customSettings.default === 'true'
                                const alias = config?.customSettings.default_alias
                                const defaultName = catalog.models.find((m) => m.name === alias)?.displayName || alias
                                const endpoint = providerHost(config?.customBaseUrl || catalog.baseUrl)
                                const matches = catalogMatches(catalog.models, query)
                                const matched = query && matches[0]
                                const count = isConfiguredTable ? p.configuredModelsCount : matches.length
                                const sample = matched || (!isConfiguredTable && matches[0])
                                const open = (view: ProviderView) => onConfigure(name, view)
                                const blurb = sample
                                    ? sample.displayName || sample.name
                                    : isConfiguredTable
                                      ? defaultName || 'No default model'
                                      : 'Discover models'
                                return (
                                    <div
                                        className="es-rule-b flex min-w-0 items-center gap-2 px-4 py-3 text-[13px] text-brand-main-100 hover:bg-[var(--es-hover)] md:gap-4"
                                        key={name}
                                    >
                                        <button
                                            className="flex min-w-0 flex-[1.15] items-center gap-3 text-left"
                                            onClick={() => open(matched ? 'models' : 'connection')}
                                        >
                                            <span className="grid size-8 shrink-0 place-items-center">
                                                <ProviderDisplay providerName={name} isActive={p.isActive} size="lg" />
                                            </span>
                                            <span className="min-w-0">
                                                <span className="block truncate text-sm font-medium text-brand-main-50">
                                                    {catalog.displayName || name}
                                                </span>
                                                <span className={sub}>
                                                    {isDefault
                                                        ? 'Default provider'
                                                        : p.isConfigured && !isConfiguredTable
                                                          ? p.isActive
                                                              ? 'Connected'
                                                              : 'Disabled'
                                                          : endpoint || name}
                                                </span>
                                                <span className={sub + ' md:hidden'}>{blurb}</span>
                                            </span>
                                        </button>
                                        <button
                                            className="hidden min-w-0 flex-1 text-left md:block"
                                            onClick={() => open('models')}
                                        >
                                            <span className="block truncate">{blurb}</span>
                                            <span className={sub}>
                                                {sample
                                                    ? matched
                                                        ? sample.name
                                                        : count + (count === 1 ? ' model' : ' models')
                                                    : isConfiguredTable
                                                      ? 'Default model'
                                                      : 'Custom catalog'}
                                                {matched && matches.length > 1 && ' +' + (matches.length - 1) + ' more'}
                                            </span>
                                        </button>
                                        {isConfiguredTable ? (
                                            <>
                                                <Button size="sm" variant="outline" onClick={() => open('models')}>
                                                    {count} {count === 1 ? 'model' : 'models'}
                                                    <ChevronRight className="size-3.5" />
                                                </Button>
                                                <button
                                                    className="hidden h-7 px-1 text-brand-main-200 hover:text-brand-main-50 sm:block"
                                                    onClick={() => open('connection')}
                                                >
                                                    Keys
                                                </button>
                                                <OverflowMenu
                                                    label="Provider actions"
                                                    actions={[
                                                        {
                                                            key: 'connection',
                                                            label: 'Connection and keys',
                                                            onSelect: () => open('connection'),
                                                        },
                                                        {
                                                            key: 'parameters',
                                                            label: 'Parameters',
                                                            onSelect: () => open('parameters'),
                                                        },
                                                        {
                                                            key: 'default',
                                                            label: isDefault ? 'Unset default' : 'Make default',
                                                            onSelect: () => onToggleDefault(name, !isDefault),
                                                            disabled:
                                                                busy || !p.isActive || (isDefault && !canUnsetDefault),
                                                        },
                                                        {
                                                            key: 'power',
                                                            label: p.isActive ? 'Disable provider' : 'Enable provider',
                                                            onSelect: () => onToggle(name, !p.isActive),
                                                            disabled: busy,
                                                        },
                                                        'separator',
                                                        {
                                                            key: 'delete',
                                                            label: 'Delete configuration',
                                                            onSelect: () => onDelete(name),
                                                            disabled: busy,
                                                        },
                                                    ]}
                                                />
                                            </>
                                        ) : (
                                            <Button
                                                size="sm"
                                                className="h-7"
                                                variant="outline"
                                                onClick={() =>
                                                    open(p.isConfigured || matched ? 'models' : 'connection')
                                                }
                                            >
                                                {p.isConfigured ? 'Manage models' : 'Set up'}
                                                <ChevronRight className="size-3.5" />
                                            </Button>
                                        )}
                                    </div>
                                )
                            })}
                        </section>
                    ),
            )}
        </div>
    )
}
