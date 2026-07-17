import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { useMemo } from 'react'
import { Iconify } from '@everstack/ui/icons'
import { Loader } from '@everstack/ui/components'
import { formatRelativeTime } from '@everstack/utils/functions/index'
import { useSites } from '@/hooks/sites/use-sites'
import type { Site } from '@/server/sites'
import { SiteStatusBadge } from '@/components/sites/site-status-badge'
import { ResponsiveTable, type ColumnConfig } from '@/ui/table'
import { formatBytes } from '@/utils/trace-formatters'

export const Route = createFileRoute('/sites/')({
    component: SitesPage,
})

function SitesPage() {
    const { data: sites = [], isLoading, error } = useSites()
    const navigate = useNavigate()

    const sortedSites = useMemo(() => {
        // Newest first.
        return [...sites].sort((a, b) => {
            const aTime = a.createdAt ? new Date(a.createdAt).getTime() : 0
            const bTime = b.createdAt ? new Date(b.createdAt).getTime() : 0
            return bTime - aTime
        })
    }, [sites])

    const columns: ColumnConfig<Site>[] = [
        {
            id: 'slug',
            header: 'Slug',
            width: 200,
            minWidth: 160,
            render: (site: Site) => (
                <Link
                    to="/sites/$slug"
                    params={{ slug: site.slug }}
                    className="truncate font-medium text-white light:text-brand-main-50 hover:text-brand-secondary-300 light:hover:text-brand-secondary-600 transition-colors"
                    onClick={(e) => e.stopPropagation()}
                >
                    {site.slug}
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
            header: 'URL',
            width: 240,
            minWidth: 180,
            copyValue: (site: Site) => site.url || false,
            render: (site: Site) => (
                <a
                    href={site.url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex items-center gap-1 truncate text-sm text-brand-main-100 hover:text-brand-secondary-300 light:hover:text-brand-secondary-600 transition-colors"
                    onClick={(e) => e.stopPropagation()}
                    title={site.url}
                >
                    <span className="truncate">{site.url.replace(/^https?:\/\//, '')}</span>
                    <Iconify.Icon icon="lucide:external-link" className="size-3 shrink-0" />
                </a>
            ),
        },
        {
            id: 'size',
            header: 'Size',
            width: 100,
            minWidth: 90,
            kind: 'number',
            render: (site: Site) => (
                <span className="truncate text-sm text-brand-main-100">{formatBytes(site.totalBytes)}</span>
            ),
        },
        {
            id: 'files',
            header: 'Files',
            width: 80,
            minWidth: 70,
            kind: 'number',
            render: (site: Site) => (
                <span className="truncate text-sm text-brand-main-100">{site.fileCount}</span>
            ),
        },
        {
            id: 'expires',
            header: 'Expires',
            width: 120,
            minWidth: 100,
            render: (site: Site) => (
                <span className="truncate text-sm text-brand-main-100">
                    {site.expiresAt ? formatRelativeTime(site.expiresAt) : 'Permanent'}
                </span>
            ),
        },
        {
            id: 'lastPublished',
            header: 'Last published',
            width: 140,
            minWidth: 120,
            render: (site: Site) => (
                <span className="truncate text-sm text-brand-main-100">
                    {site.lastPublishedAt ? formatRelativeTime(site.lastPublishedAt) : 'Never'}
                </span>
            ),
        },
    ]

    return (
        <div className="flex flex-col h-full w-full">
            <div className="min-h-0 h-full justify-center items-center overflow-hidden flex flex-col">
                {isLoading ? (
                    <div className="flex-1 flex items-center justify-center text-white/70 light:text-black/70">
                        <Loader loaderText="Loading sites..." />
                    </div>
                ) : error ? (
                    <div className="flex-1 flex items-center justify-center text-red-400 light:text-red-600">
                        Error loading sites: {error.message}
                    </div>
                ) : sites.length === 0 ? (
                    <div className="flex-1 flex flex-col h-full items-center justify-center">
                        <div className="relative mb-6">
                            <div className="absolute inset-0 bg-brand-secondary-500/20 rounded-full blur-xl" />
                            <div className="relative rounded-xl border border-brand-main-600 bg-brand-main-800/80 p-4">
                                <Iconify.Icon
                                    icon="lucide:globe"
                                    className="size-8 text-brand-secondary-400"
                                />
                            </div>
                        </div>
                        <h3 className="text-base font-medium text-white light:text-brand-main-50 mb-2">
                            No sites yet
                        </h3>
                        <p className="text-sm text-white/50 light:text-black/50 max-w-md text-center leading-relaxed mb-4">
                            Publish a directory of static files and get a live evs.run URL in seconds:
                        </p>
                        <code className="rounded border border-brand-main-600 bg-brand-main-800/80 px-3 py-2 font-mono text-xs text-brand-secondary-200 light:text-brand-secondary-700">
                            evs sites publish ./dist
                        </code>
                    </div>
                ) : (
                    <div className="flex h-full w-full flex-col">
                        <div className="min-h-0 flex-1">
                            <ResponsiveTable
                                columns={columns}
                                data={sortedSites}
                                enableResizing={true}
                                minTableWidth="100%"
                                rowKey={(site) => site.slug}
                                onRowClick={(site) =>
                                    navigate({ to: '/sites/$slug', params: { slug: site.slug } })
                                }
                                emptyMessage="No sites found."
                            />
                        </div>
                    </div>
                )}
            </div>
        </div>
    )
}
