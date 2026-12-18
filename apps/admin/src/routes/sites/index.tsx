import { CloudUpload, EyeOff, Globe, PanelTop, Search as SearchIcon } from 'lucide-react'
import { ListError } from '@/components/layout/shell/list-error'
import { replayMask } from '@/lib/replay-privacy'
import { createFileRoute, useNavigate } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { z } from 'zod'
import { Button } from '@everstack/ui/components'
import { RuleIcon, SkelBlock, SkelLine } from '@everstack/ui/rows'
import { formatRelativeTime } from '@everstack/utils/functions/index'
import { useHostingCapabilities, useSites } from '@/hooks/sites/use-sites'
import type { Site } from '@/server/sites'
import { SiteStatusBadge } from '@/components/sites/site-status-badge'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { PublishSiteDialog } from '@/components/sites/publish-site-dialog'
import { filterCustomerSites } from '@/components/sites/customer-sites-model'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import { PageViews, type PageView } from '@/components/layout/shell/page-views'
import { PrimaryAction, ToolbarSearch } from '@/components/layout/shell/toolbar-controls'
import { restorePageMemory, useRememberPage } from '@/lib/page-memory'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { LoadingTable } from '@/ui/loading-table'
import { formatBytes } from '@/utils/trace-formatters'

/** The states a site can be narrowed to, in the order their views are listed. */
const STATUS_VIEWS = ['active', 'disabled', 'expired'] as const
type StatusView = (typeof STATUS_VIEWS)[number]
const STATUS_LABELS: Record<StatusView, string> = {
  active: 'Active',
  disabled: 'Disabled',
  expired: 'Expired',
}

const sitesSearchSchema = z.object({
  status: z.enum(STATUS_VIEWS).optional().catch(undefined),
  search: z.string().optional().catch(undefined),
})

/** Only the status view is remembered; a search is a one-off. */
const MEMORY_KEYS = ['status'] as const

export const Route = createFileRoute('/sites/')({
  component: SitesPage,
  validateSearch: sitesSearchSchema,
  beforeLoad: restorePageMemory('sites', MEMORY_KEYS, (s) => sitesSearchSchema.safeParse(s).success),
})

function SitesPage() {
  const search = Route.useSearch()
  const navigate = useNavigate()
  const navigateSites = Route.useNavigate()
  useRememberPage('sites', { status: search.status }, MEMORY_KEYS)
  const update = (patch: Partial<z.infer<typeof sitesSearchSchema>>) =>
    navigateSites({ search: (prev) => ({ ...prev, ...patch }), replace: true })
  const availability = useHostingCapabilities()
  const capabilities = availability.data
  const { data: sites = [], isLoading, error, refetch } = useSites(capabilities?.hostingEnabled === true)
  const [publishOpen, setPublishOpen] = useState(false)

  // Hosting is a per-deployment capability: self-hosted installs and any
  // environment without the R2/KV configuration register SitesService but
  // answer Unavailable. That is a switched-off feature, not a failure.
  const hostingOff = !!capabilities && !capabilities.hostingEnabled
  const statusView = search.status ?? 'all'
  const searched = useMemo(
    () => filterCustomerSites(sites, search.search ?? '', 'all'),
    [sites, search.search],
  )
  const filteredSites = useMemo(
    () => (statusView === 'all' ? searched : searched.filter((site) => site.status === statusView)),
    [searched, statusView],
  )

  // One view per state the sites are actually in, plus the open one.
  const statusTabs: PageView<string>[] = [
    { key: 'all', label: 'All', count: searched.length },
    ...STATUS_VIEWS.filter((s) => s === statusView || sites.some((site) => site.status === s)).map((s) => ({
      key: s,
      label: STATUS_LABELS[s],
      count: searched.filter((site) => site.status === s).length,
    })),
  ]
  const canPublish = usePermissions().can('resource:edit')
  const publish = capabilities?.hostingEnabled && canPublish ? () => setPublishOpen(true) : undefined

  const columns = useMemo<ColumnConfig<Site>[]>(
    () => [
      {
        id: 'site',
        header: 'Site',
        width: 260,
        minWidth: 190,
        render: (site) => (
          <div className="flex min-w-0 items-center gap-2.5">
            <RuleIcon icon={<Globe aria-hidden className="size-3.5" />} className="size-7" />
            <div className="min-w-0">
              <div className="truncate text-xs font-medium text-brand-main-50">
                {site.slug}
              </div>
              <div className="mt-0.5 truncate font-mono text-[10px] text-brand-main-300">
                {site.url.replace(/^https?:\/\//, '')}
              </div>
            </div>
          </div>
        ),
      },
      {
        id: 'status',
        header: 'Status',
        width: 105,
        minWidth: 90,
        render: (site) => <SiteStatusBadge status={site.status} />,
      },
      {
        id: 'production',
        header: 'Production',
        width: 125,
        minWidth: 110,
        render: (site) => (
          <div className="flex items-center gap-2">
            <span
              className={`size-1.5 shrink-0 rounded-full ${
                site.status === 'active'
                  ? 'bg-success-solid'
                  : site.status === 'disabled'
                    ? 'bg-danger-solid'
                    : 'bg-warning-solid'
              }`}
            />
            <span className="font-mono text-xs text-brand-main-100">
              v{site.currentVersion}
            </span>
          </div>
        ),
      },
      {
        id: 'routing',
        header: 'Routing',
        width: 125,
        minWidth: 105,
        render: (site) => (
          <span className="text-xs text-brand-main-100">
            {site.spaFallback ? 'SPA fallback' : 'Static'}
          </span>
        ),
      },
      {
        id: 'access',
        header: 'Indexing',
        width: 115,
        minWidth: 95,
        render: (site) => (
          <span className="inline-flex items-center gap-1.5 text-xs text-brand-main-100">
            {site.access === 'noindex'
              ? <EyeOff aria-hidden className="size-3 text-brand-main-300" />
              : <SearchIcon aria-hidden className="size-3 text-brand-main-300" />}
            {site.access === 'noindex' ? 'No index' : 'Indexable'}
          </span>
        ),
      },
      {
        id: 'files',
        header: 'Files',
        width: 85,
        minWidth: 70,
        align: 'right',
        render: (site) => (
          <span className="font-mono text-xs tabular-nums text-brand-main-100">
            {site.fileCount.toLocaleString()}
          </span>
        ),
      },
      {
        id: 'storage',
        header: 'Storage',
        width: 110,
        minWidth: 90,
        align: 'right',
        render: (site) => (
          <span className="font-mono text-xs tabular-nums text-brand-main-100">
            {formatBytes(site.totalBytes)}
          </span>
        ),
      },
      {
        id: 'published',
        header: 'Last published',
        width: 155,
        minWidth: 130,
        render: (site) => (
          <span className="text-xs text-brand-main-100">
            {site.lastPublishedAt
              ? formatRelativeTime(site.lastPublishedAt)
              : 'Not published'}
          </span>
        ),
      },
    ],
    [],
  )

  const loading = isLoading || availability.isLoading

  return (
    <div className="flex h-full min-h-0 w-full flex-col overflow-hidden">
      {(loading || (capabilities?.hostingEnabled && sites.length > 0)) && (
        <PageToolbar>
          {loading ? (
            <div aria-hidden className="flex h-7 items-center gap-4">
              <SkelBlock className="h-6 w-11" />
              <SkelLine className="w-12" />
              <SkelLine className="w-16" />
            </div>
          ) : (
            <PageViews<string>
              label="Site states"
              value={statusView}
              onChange={(value) => update({ status: value === 'all' ? undefined : (value as StatusView) })}
              tabs={statusTabs}
            />
          )}
        </PageToolbar>
      )}
      {capabilities?.hostingEnabled && (
        <PageTabsTrailing>
          <div className="flex items-center gap-1.5 empty:hidden max-sm:gap-0.5" {...replayMask}>
            {(sites.length > 0 || !!search.search) && (
              <ToolbarSearch
                compact
                label="Search sites"
                placeholder="Search sites or domains"
                value={search.search ?? ''}
                onChange={(q) => update({ search: q || undefined })}
              />
            )}
            {publish && (
              <PrimaryAction
                compact
                label="Publish site"
                className="h-7"
                icon={<CloudUpload aria-hidden />}
                onClick={publish}
              />
            )}
          </div>
        </PageTabsTrailing>
      )}

      {hostingOff ? (
        <ListEmpty icon={Globe} title="Site hosting is not enabled on this deployment">
          An administrator needs to configure storage and edge routing before you can publish a site.
        </ListEmpty>
      ) : availability.error && !capabilities ? (
        <ListError title="Couldn't check site hosting" error={availability.error} onRetry={availability.refetch} />
      ) : loading ? (
        <LoadingTable label="Loading sites" tableId="customer-sites" columns={columns} identityColumn="site" />
      ) : error ? (
        <ListError title="Couldn't load sites" error={error} onRetry={refetch} />
      ) : sites.length === 0 ? (
        <ListEmpty
          icon={PanelTop}
          title="No sites yet"
        >
          Publish a build folder to get a public address on {capabilities?.baseDomain || 'evs.run'}.
        </ListEmpty>
      ) : filteredSites.length === 0 ? (
        <ListEmpty
          icon={SearchIcon}
          title="No sites match"
          action={
            <Button variant="outline" onClick={() => update({ search: undefined, status: undefined })}>
              Clear search and filters
            </Button>
          }
        />
      ) : (
        <ResponsiveTable
          tableId="customer-sites"
          columns={columns}
          data={filteredSites}
          enableResizing
          enableColumnPersistence
          minTableWidth="100%"
          emptyMessage="No sites match this view."
          onRowClick={(site) =>
            navigate({ to: '/sites/$slug', params: { slug: site.slug } })
          }
          rowKey={(site) => site.id || site.slug}
        />
      )}

      {publish && <PublishSiteDialog open={publishOpen} onOpenChange={setPublishOpen} baseDomain={capabilities?.baseDomain} hostLabelSuffix={capabilities?.hostLabelSuffix} />}
    </div>
  )
}
