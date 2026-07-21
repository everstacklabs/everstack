import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import { Button, Loader } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { formatRelativeTime } from '@everstack/utils/functions/index'
import { useSites } from '@/hooks/sites/use-sites'
import type { Site } from '@/server/sites'
import { SiteStatusBadge } from '@/components/sites/site-status-badge'
import { SitesSectionNav } from '@/components/sites/sites-section-nav'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { formatBytes } from '@/utils/trace-formatters'

const { Input } = ui

export const Route = createFileRoute('/sites/')({
  component: SitesPage,
})

function SitesPage() {
  const { data: sites = [], isLoading, isFetching, error, refetch } = useSites()
  const navigate = useNavigate()
  const [search, setSearch] = useState('')

  const sortedSites = useMemo(() => {
    const query = search.trim().toLowerCase()
    return [...sites]
      .filter((site) => {
        if (!query) return true
        return (
          site.slug.toLowerCase().includes(query) ||
          site.url.toLowerCase().includes(query) ||
          site.status.includes(query)
        )
      })
      .sort((a, b) => {
        const aTime = a.lastPublishedAt
          ? new Date(a.lastPublishedAt).getTime()
          : 0
        const bTime = b.lastPublishedAt
          ? new Date(b.lastPublishedAt).getTime()
          : 0
        return bTime - aTime
      })
  }, [search, sites])

  const totalBytes = useMemo(
    () => sites.reduce((total, site) => total + site.totalBytes, 0),
    [sites],
  )

  const columns: ColumnConfig<Site>[] = [
    {
      id: 'slug',
      header: 'Site',
      width: 240,
      minWidth: 180,
      render: (site: Site) => (
        <Link
          to="/sites/$slug"
          params={{ slug: site.slug }}
          className="flex min-w-0 items-center gap-2 text-xs font-medium text-brand-secondary-100 transition-colors hover:text-white light:hover:text-brand-main-50"
          onClick={(event) => event.stopPropagation()}
        >
          <span className="flex size-6 shrink-0 items-center justify-center rounded border border-brand-main-600 bg-brand-main-900/60 text-brand-secondary-300">
            <Iconify.Icon icon="lucide:globe-2" className="size-3.5" />
          </span>
          <span className="truncate">{site.slug}</span>
        </Link>
      ),
    },
    {
      id: 'status',
      header: 'Status',
      width: 100,
      minWidth: 90,
      render: (site: Site) => <SiteStatusBadge status={site.status} />,
    },
    {
      id: 'url',
      header: 'Domain',
      width: 260,
      minWidth: 180,
      copyValue: (site: Site) => site.url || false,
      render: (site: Site) => (
        <a
          href={site.url}
          target="_blank"
          rel="noopener noreferrer"
          className="inline-flex max-w-full items-center gap-1 font-mono text-xs text-brand-main-100 transition-colors hover:text-brand-secondary-300 light:hover:text-brand-secondary-600"
          onClick={(event) => event.stopPropagation()}
          title={site.url}
        >
          <span className="truncate">
            {site.url.replace(/^https?:\/\//, '')}
          </span>
          <Iconify.Icon
            icon="lucide:external-link"
            className="size-3 shrink-0"
          />
        </a>
      ),
    },
    {
      id: 'access',
      header: 'Indexing',
      width: 100,
      minWidth: 90,
      render: (site: Site) => (
        <span className="rounded bg-brand-main-700/40 px-1.5 py-0.5 text-[10px] font-medium text-brand-main-200">
          {site.access === 'noindex' ? 'No index' : 'Public'}
        </span>
      ),
    },
    {
      id: 'version',
      header: 'Version',
      width: 84,
      minWidth: 76,
      kind: 'number',
      render: (site: Site) => (
        <span className="font-mono text-xs text-brand-main-100">
          v{site.currentVersion}
        </span>
      ),
    },
    {
      id: 'size',
      header: 'Storage',
      width: 100,
      minWidth: 90,
      kind: 'number',
      render: (site: Site) => (
        <span className="text-xs tabular-nums text-brand-main-100">
          {formatBytes(site.totalBytes)}
        </span>
      ),
    },
    {
      id: 'files',
      header: 'Files',
      width: 76,
      minWidth: 68,
      kind: 'number',
      render: (site: Site) => (
        <span className="text-xs tabular-nums text-brand-main-100">
          {site.fileCount}
        </span>
      ),
    },
    {
      id: 'lastPublished',
      header: 'Published',
      width: 150,
      minWidth: 130,
      render: (site: Site) => (
        <span className="truncate text-xs text-brand-main-100">
          {site.lastPublishedAt
            ? formatRelativeTime(site.lastPublishedAt)
            : 'Never'}
        </span>
      ),
    },
  ]

  return (
    <div className="flex h-full w-full flex-col overflow-hidden">
      <SitesSectionNav scope="tenant" />

      <div className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-b border-brand-main-800/40 bg-brand-main-900/20 px-3 py-2">
        <div className="relative min-w-[220px] max-w-sm flex-1">
          <Iconify.Icon
            icon="lucide:search"
            className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-white/35 light:text-black/35"
          />
          <Input
            value={search}
            onChange={(event) => setSearch(event.target.value)}
            placeholder="Search sites or domains"
            aria-label="Search sites"
            className="h-8 border-brand-main-700 bg-brand-main-900/60 pl-8 text-xs"
          />
        </div>
        <div className="flex items-center gap-3 text-[11px] text-white/45 light:text-black/45">
          <span>
            {sortedSites.length === sites.length
              ? `${sites.length} ${sites.length === 1 ? 'site' : 'sites'}`
              : `${sortedSites.length} of ${sites.length}`}
          </span>
          <span className="h-3 w-px bg-brand-main-700" />
          <span>{formatBytes(totalBytes)} stored</span>
          <Button
            variant="outline"
            size="sm"
            disabled={isFetching}
            onClick={() => refetch()}
            className="h-8 gap-1.5 px-2.5 text-xs"
          >
            <Iconify.Icon
              icon="lucide:refresh-cw"
              className={`size-3.5 ${isFetching ? 'animate-spin' : ''}`}
            />
            Refresh
          </Button>
        </div>
      </div>

      <div className="flex min-h-0 flex-1 flex-col overflow-hidden">
        {isLoading ? (
          <div className="flex flex-1 items-center justify-center text-white/70 light:text-black/70">
            <Loader loaderText="Loading sites..." />
          </div>
        ) : error ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-3 px-6 text-center">
            <div className="flex size-10 items-center justify-center rounded border border-red-500/25 bg-red-500/10 text-red-300 light:text-red-600">
              <Iconify.Icon icon="lucide:triangle-alert" className="size-5" />
            </div>
            <div>
              <p className="text-sm font-medium text-white light:text-brand-main-50">
                Sites could not be loaded
              </p>
              <p className="mt-1 max-w-lg text-xs text-white/45 light:text-black/50">
                {error.message}
              </p>
            </div>
            <Button variant="outline" size="sm" onClick={() => refetch()}>
              Try again
            </Button>
          </div>
        ) : sites.length === 0 ? (
          <div className="flex h-full flex-1 flex-col items-center justify-center px-6">
            <div className="relative mb-6">
              <div className="absolute inset-0 rounded-full bg-brand-secondary-500/20 blur-xl" />
              <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                <Iconify.Icon
                  icon="lucide:globe-2"
                  className="size-8 text-brand-secondary-400"
                />
              </div>
            </div>
            <h3 className="mb-2 text-base font-medium text-white light:text-brand-main-50">
              No published sites
            </h3>
            <p className="mb-4 max-w-md text-center text-sm leading-relaxed text-white/50 light:text-black/50">
              Publish a static build from the CLI. It will appear here with its
              live domain, current version, storage, and serving settings.
            </p>
            <code className="rounded border border-brand-main-600 bg-brand-main-800/80 px-3 py-2 font-mono text-xs text-brand-secondary-200 light:text-brand-secondary-700">
              evs sites publish ./dist
            </code>
          </div>
        ) : (
          <ResponsiveTable
            columns={columns}
            data={sortedSites}
            enableResizing
            minTableWidth="100%"
            rowKey={(site) => site.slug}
            onRowClick={(site) =>
              navigate({
                to: '/sites/$slug',
                params: { slug: site.slug },
              })
            }
            emptyMessage="No sites match this search."
          />
        )}
      </div>
    </div>
  )
}
