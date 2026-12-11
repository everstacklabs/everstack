import { NotificationTargetSheet } from '@/components/observability/alerts/destination-sheet'
import { useNotificationTargets, useTestNotificationTarget } from '@/hooks/observability/use-alerts'
import { useGitHubInstallations } from '@/hooks/integrations/use-github'
import { Button, toast } from '@everstack/ui/components'
import type { NotificationTarget } from '@/server/alerts'
import { createFileRoute, Link } from '@tanstack/react-router'
import { useEffect, useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import { RuleIcon, SkelLine, SkelRows } from '@everstack/ui/rows'
import { cn } from '@/lib/utils'
import { GitHubIntegration } from '@/components/settings/integrations/github-integration'
import { integrationsCatalog, type IntegrationCatalogItem } from '@/components/settings/integrations/integrations-catalog'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageViews } from '@/components/layout/shell/page-views'
import { FilterChips, FilterMenu, ToolbarSearch, type FilterDimension } from '@/components/layout/shell/toolbar-controls'
import {
    CARD,
    SETTINGS_LINK,
    SettingsCard,
    SettingsNote,
    SettingsRow,
} from '@/components/deployments/sandbox/settings-rows'
import { restorePageMemory, searchNamesAny, useRememberPage } from '@/lib/page-memory'
import { replayMask } from '@/lib/replay-privacy'
import { z } from 'zod'
import { FeatureKey } from '@/config/features'
import { useFeatureGate } from '@/hooks/ee/use-feature-gate'
import { cleanErrorMessage, isFeatureGateError } from '@/lib/feature-gate-error'
import { NoticeBand } from '@/components/settings/usage/notice-band'

const INTEGRATION_VIEWS = ['all', 'available', 'planned'] as const
type IntegrationView = (typeof INTEGRATION_VIEWS)[number]

const integrationsSearchSchema = z.object({
    integration: z.string().optional(),
    view: z.enum(INTEGRATION_VIEWS).optional().catch(undefined),
    category: z.string().optional().catch(undefined),
    search: z.string().optional().catch(undefined),
})

/** Only the view is remembered; a search or a category is a one-off. */
const MEMORY_KEYS = ['view'] as const

const restoreView = restorePageMemory('settings-integrations', MEMORY_KEYS, (s) => integrationsSearchSchema.safeParse(s).success)

export const Route = createFileRoute('/settings/integrations')({
    component: IntegrationsPage,
    validateSearch: integrationsSearchSchema,
    // A link to one integration opens it in the full list; a remembered view
    // could hide it and close its sheet.
    beforeLoad: (ctx) => {
        if (searchNamesAny(ctx.location.searchStr, ['integration'])) return
        restoreView(ctx)
    },
})

const { Sheet, SheetContent, SheetHeader, SheetBody, SheetTitle, SheetDescription } = ui

const STATUS_ORDER = {
    live: 0,
    beta: 1,
    coming_soon: 2,
} as const

function searchable(integration: IntegrationCatalogItem) {
    return [
        integration.name,
        integration.category,
        integration.description,
        ...integration.capabilities,
        ...integration.keywords,
    ]
        .join(' ')
        .toLowerCase()
}

function plural(count: number, word: string) {
    return `${count} ${word}${count === 1 ? '' : 's'}`
}

function IntegrationsPage() {
    const {
        data: targets,
        isLoading: loadingTargets,
        error: targetsError,
        refetch: refetchTargets,
        isFetching: refetchingTargets,
    } = useNotificationTargets()
    // Alert destinations follow the alerts plan gate. Where alerts are not on
    // the plan the gateway refuses the list; that refusal is the plan, not a
    // failure. Only a refused list counts, so nothing flashes while the
    const alertsGate = useFeatureGate(FeatureKey.ALERTS)
    const destinationsOffPlan = !!targetsError && (isFeatureGateError(targetsError) || alertsGate.isBlocked)
    const destinationsFailed = !!targetsError && !destinationsOffPlan
    const github = useGitHubInstallations()
    const testDestination = useTestNotificationTarget()
    const [editTarget, setEditTarget] = useState<NotificationTarget>()
    const [addingDestination, setAddingDestination] = useState(false)
    const search = Route.useSearch()
    const navigate = Route.useNavigate()
    useRememberPage('settings-integrations', { view: search.view }, MEMORY_KEYS)
    const view: IntegrationView = search.view ?? 'all'
    const category = search.category
    const query = (search.search ?? '').trim().toLowerCase()
    const update = (patch: Partial<z.infer<typeof integrationsSearchSchema>>) =>
        navigate({ search: (prev) => ({ ...prev, ...patch }), replace: true })

    const categoryOptions = useMemo(
        () => Array.from(new Set(integrationsCatalog.map((integration) => integration.category))),
        []
    )

    // Search and category narrow every view; the views split what is left.
    const narrowed = useMemo(
        () =>
            integrationsCatalog
                .filter((integration) => {
                    if (category && integration.category !== category) return false
                    return !query || searchable(integration).includes(query)
                })
                .sort((a, b) => STATUS_ORDER[a.status] - STATUS_ORDER[b.status] || a.name.localeCompare(b.name)),
        [category, query]
    )
    const planned = narrowed.filter((integration) => integration.status === 'coming_soon')
    const available = narrowed.filter((integration) => integration.status !== 'coming_soon')
    const filteredIntegrations = view === 'available' ? available : view === 'planned' ? planned : narrowed

    const selectedIntegrationId = search.integration ?? null
    const selectedIntegration = useMemo(
        () => integrationsCatalog.find((integration) => integration.id === selectedIntegrationId) ?? null,
        [selectedIntegrationId]
    )

    const setSelectedIntegration = (id?: string) => {
        navigate({
            replace: true,
            search: (prev) => ({
                ...prev,
                integration: id || undefined,
            }),
        })
    }

    useEffect(() => {
        if (!selectedIntegrationId) return
        if (filteredIntegrations.some((integration) => integration.id === selectedIntegrationId)) return

        navigate({
            replace: true,
            search: (prev) => ({
                ...prev,
                integration: undefined,
            }),
        })
    }, [filteredIntegrations, navigate, selectedIntegrationId])

    const openDetail = (integrationId: string) => {
        setSelectedIntegration(integrationId)
    }

    const closeDetail = (open: boolean) => {
        if (open) return
        setSelectedIntegration(undefined)
    }

    const resetFilters = () => update({ search: undefined, category: undefined, view: undefined })

    const dimensions: FilterDimension[] = [
        {
            key: 'category',
            label: 'Category',
            value: category,
            options: categoryOptions.map((option) => ({
                value: option,
                label: option,
                count: integrationsCatalog.filter((integration) => integration.category === option).length,
            })),
            onChange: (value) => update({ category: value }),
        },
    ]

    const destinationsFor = (integration: IntegrationCatalogItem) =>
        targets?.filter((target) => target.targetType === integration.targetType) ?? []

    return (
        <div className="flex h-full w-full flex-col">
            <PageToolbar>
                <PageViews<IntegrationView>
                    label="Integration views"
                    value={view}
                    onChange={(value) => update({ view: value === 'all' ? undefined : value })}
                    tabs={[
                        { key: 'all', label: 'All', count: narrowed.length },
                        { key: 'available', label: 'Available', count: available.length },
                        { key: 'planned', label: 'Planned', count: planned.length },
                    ]}
                />
                <span className="ml-auto" />
                <FilterMenu dimensions={dimensions} />
                <ToolbarSearch
                    label="Search integrations"
                    placeholder="Search integrations"
                    value={search.search ?? ''}
                    onChange={(q) => update({ search: q || undefined })}
                    className="max-md:w-auto max-md:min-w-28 max-md:flex-1"
                />
            </PageToolbar>

            <FilterChips dimensions={dimensions} className="px-4 py-2 es-rule-b" />

            <div className="min-h-0 flex-1 overflow-auto">
                {filteredIntegrations.length === 0 ? (
                    <ListEmpty
                        icon="lucide:search"
                        title="No integrations match"
                        action={
                            <Button variant="outline" onClick={resetFilters}>
                                Clear search and filters
                            </Button>
                        }
                    />
                ) : (
                    <>
                    {destinationsFailed && filteredIntegrations.some((i) => i.type === 'alert_destination') && (
                        <NoticeBand
                            tone="danger"
                            icon="lucide:triangle-alert"
                            title="Couldn’t check alert destinations"
                            action={
                                <Button size="sm" variant="outline" disabled={refetchingTargets} onClick={() => void refetchTargets()}>
                                    {refetchingTargets ? 'Retrying…' : 'Try again'}
                                </Button>
                            }
                        >
                            {cleanErrorMessage(targetsError)}
                        </NoticeBand>
                    )}
                    <ul aria-label="Integrations">
                        {filteredIntegrations.map((integration) => {
                            let state: React.ReactNode
                            let action = 'View'
                            if (integration.type === 'alert_destination') {
                                const count = destinationsFor(integration).length
                                action = destinationsOffPlan ? 'View' : count > 0 ? 'Manage' : 'Connect'
                                // A failed check is said once above the list, not on every row.
                                state = destinationsOffPlan
                                    ? 'Not on your plan'
                                    : loadingTargets
                                        ? null
                                        : destinationsFailed
                                            ? undefined
                                            : count > 0
                                                ? plural(count, 'destination')
                                                : 'Not set up'
                            } else if (integration.type === 'github') {
                                const count = github.data?.length ?? 0
                                action = count > 0 ? 'Manage' : 'Connect'
                                state = github.isLoading
                                    ? null
                                    : github.isError
                                        ? 'Couldn’t check connections'
                                        : count > 0
                                            ? `Connected to ${plural(count, 'account')}`
                                            : 'Not connected'
                            } else {
                                state = 'Planned'
                            }
                            const beta = integration.status === 'beta'
                            return (
                                <li
                                    key={integration.id}
                                    onClick={() => openDetail(integration.id)}
                                    className={cn(
                                        'flex cursor-pointer items-center gap-3 px-4 py-3 es-rule-b transition-colors hover:bg-[var(--es-hover)]',
                                        selectedIntegration?.id === integration.id && 'bg-[var(--es-press)]'
                                    )}
                                >
                                    <RuleIcon icon={integration.icon} />
                                    <div className="min-w-0 flex-1">
                                        <p className="truncate text-sm font-medium text-brand-main-50">
                                            {integration.name}
                                            {beta && <span className="ml-2 text-xs font-normal text-brand-main-400">Beta</span>}
                                        </p>
                                        {state === null ? (
                                            <SkelLine className="mt-1.5 h-2 w-40 max-w-full opacity-70" />
                                        ) : (
                                            <p className="mt-0.5 truncate text-xs text-brand-main-400">
                                                {state !== undefined && (
                                                    <>
                                                        <span className="text-brand-main-200">{state}</span>
                                                        {' · '}
                                                    </>
                                                )}
                                                {integration.description}
                                            </p>
                                        )}
                                    </div>
                                    <span className="hidden shrink-0 text-xs text-brand-main-400 md:inline">{integration.category}</span>
                                    <Button
                                        size="sm"
                                        variant="outline"
                                        onClick={(event) => {
                                            event.stopPropagation()
                                            openDetail(integration.id)
                                        }}
                                    >
                                        {action}
                                        <span className="sr-only"> {integration.name}</span>
                                    </Button>
                                </li>
                            )
                        })}
                    </ul>
                    </>
                )}
            </div>

            <Sheet open={!!selectedIntegration && !addingDestination && !editTarget} onOpenChange={closeDetail}>
                <SheetContent side="right" className="w-full sm:max-w-4xl max-h-[100vh] overflow-y-auto scrollbar-macos">
                    <SheetHeader>
                        <SheetTitle className="text-base">
                            {selectedIntegration ? `${selectedIntegration.name} integration` : 'Integration'}
                        </SheetTitle>
                        <SheetDescription className="sr-only">{selectedIntegration?.description}</SheetDescription>
                    </SheetHeader>
                    <SheetBody className="py-4">
                        {selectedIntegration?.type === 'alert_destination' ? (
                            <div className="space-y-5">
                                <IntegrationSummary integration={selectedIntegration} />
                                <SettingsCard
                                    id="alert-destinations"
                                    title="Alert destinations"
                                    action={
                                        destinationsOffPlan ? undefined : (
                                            <Button size="sm" onClick={() => setAddingDestination(true)}>
                                                Add {selectedIntegration.name} destination
                                            </Button>
                                        )
                                    }
                                >
                                    {destinationsOffPlan ? (
                                        <SettingsNote>Alert destinations are not on your plan.</SettingsNote>
                                    ) : targetsError ? (
                                        <SettingsNote tone="bad">Couldn’t load destinations.</SettingsNote>
                                    ) : loadingTargets ? (
                                        <SkelRows count={2} label="Loading destinations" bare lead="none" lines={2} trail="button" />
                                    ) : destinationsFor(selectedIntegration).length > 0 ? (
                                        destinationsFor(selectedIntegration).map((t) => (
                                            <SettingsRow
                                                key={t.id}
                                                label={<span {...replayMask}>{t.name}</span>}
                                                detail={t.enabled ? 'Enabled' : 'Off'}
                                            >
                                                <Button size="sm" variant="outline" onClick={() => setEditTarget(t)}>
                                                    Edit
                                                </Button>
                                                <Button
                                                    size="sm"
                                                    variant="outline"
                                                    disabled={testDestination.isPending}
                                                    onClick={() =>
                                                        testDestination.mutate(t.id, {
                                                            onSuccess: (result) =>
                                                                result.success ? toast.success('Test delivered') : toast.error(result.message),
                                                            onError: () => toast.error('Could not send the test'),
                                                        })
                                                    }
                                                >
                                                    Send test
                                                </Button>
                                            </SettingsRow>
                                        ))
                                    ) : (
                                        <SettingsNote>No destinations configured.</SettingsNote>
                                    )}
                                </SettingsCard>
                                <Link to="/observability/alerts" search={{ tab: 'destinations' }} className={SETTINGS_LINK}>
                                    Manage destinations in Alerts
                                </Link>
                            </div>
                        ) : selectedIntegration?.id === 'github' ? (
                            <GitHubIntegration
                                name={selectedIntegration.name}
                                icon={selectedIntegration.icon}
                                category={selectedIntegration.category}
                                status={selectedIntegration.status}
                                description={selectedIntegration.description}
                                capabilities={selectedIntegration.capabilities}
                            />
                        ) : selectedIntegration ? (
                            <PlaceholderIntegrationDetail integration={selectedIntegration} />
                        ) : null}
                    </SheetBody>
                </SheetContent>
            </Sheet>
            <NotificationTargetSheet mode={editTarget ? 'edit' : 'create'} target={editTarget} initialType={selectedIntegration?.targetType}
                open={!!selectedIntegration && (addingDestination || !!editTarget)} onOpenChange={value => {
                    if (!value) { setAddingDestination(false); setEditTarget(undefined) }
                }} />

        </div>
    )
}

/** The integration in a few words: its mark, name, category and what it does. */
function IntegrationSummary({ integration }: { integration: IntegrationCatalogItem }) {
    return (
        <section aria-label="Summary" className={`${CARD} flex flex-wrap items-center gap-x-4 gap-y-2 p-4`}>
            <RuleIcon icon={integration.icon} className="size-10 rounded-lg" />
            <div className="min-w-0 flex-1">
                <p className="truncate text-[15px] font-medium text-brand-main-50">{integration.name}</p>
                <p className="mt-0.5 text-xs text-brand-main-400">
                    {integration.category} · {integration.description}
                </p>
            </div>
        </section>
    )
}

function PlaceholderIntegrationDetail({ integration }: { integration: IntegrationCatalogItem }) {
    return (
        <div className="space-y-5">
            <IntegrationSummary integration={integration} />
            <SettingsCard
                id="planned-capabilities"
                title="Planned capabilities"
                headline="On the roadmap"
                sub="This panel turns on as soon as its APIs and sign-in flow are ready."
            >
                {integration.capabilities.map((capability) => (
                    <SettingsRow key={capability} label={capability} />
                ))}
            </SettingsCard>
        </div>
    )
}
