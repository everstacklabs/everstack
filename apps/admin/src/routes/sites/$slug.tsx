import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { useState } from 'react'
import { ui } from '@everstack/ui'
import { Loader, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { formatRelativeTime } from '@everstack/utils/functions/index'
import { useDeleteSite, useSite, useUpdateSite } from '@/hooks/sites/use-sites'
import type { SiteAccess } from '@/server/sites'
import { SiteStatusBadge } from '@/components/sites/site-status-badge'
import { formatBytes } from '@/utils/trace-formatters'

const {
    Button,
    Dialog,
    DialogContent,
    DialogDescription,
    DialogTitle,
    Select,
    SelectContent,
    SelectItem,
    SelectTrigger,
    SelectValue,
    Switch,
} = ui

export const Route = createFileRoute('/sites/$slug')({
    component: SiteDetailPage,
})

function SiteDetailPage() {
    const { slug } = Route.useParams()
    const navigate = useNavigate()
    const { data: site, isLoading, error } = useSite(slug)
    const updateSiteMutation = useUpdateSite()
    const deleteSiteMutation = useDeleteSite()
    const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false)

    if (isLoading) {
        return (
            <div className="flex h-full w-full items-center justify-center text-white/70 light:text-black/70">
                <Loader loaderText="Loading site..." />
            </div>
        )
    }

    if (error || !site) {
        return (
            <div className="flex h-full w-full flex-col items-center justify-center gap-3">
                <p className="text-sm text-red-400 light:text-red-600">
                    {error ? `Error loading site: ${error.message}` : 'Site not found.'}
                </p>
                <Link
                    to="/sites"
                    className="text-sm text-brand-secondary-300 light:text-brand-secondary-600 hover:underline"
                >
                    Back to sites
                </Link>
            </div>
        )
    }

    const handleUpdate = (changes: { spaFallback?: boolean; access?: SiteAccess }) => {
        updateSiteMutation.mutate(
            { slug: site.slug, ...changes },
            {
                onSuccess: () => toast.success('Site settings updated'),
                onError: (e) => toast.error(`Update failed: ${e.message}`),
            },
        )
    }

    const handleCopyUrl = async () => {
        try {
            await copyToClipboard(site.url)
            toast.success('URL copied to clipboard')
        } catch {
            toast.error('Failed to copy URL')
        }
    }

    const handleDelete = async () => {
        try {
            await deleteSiteMutation.mutateAsync(site.slug)
            setDeleteConfirmOpen(false)
            toast.success('Site deleted')
            navigate({ to: '/sites' })
        } catch (err) {
            console.error('Failed to delete site:', err)
            toast.error('Failed to delete site')
        }
    }

    return (
        <div className="flex h-full w-full flex-col overflow-hidden">
            {/* Header */}
            <div className="flex items-center gap-3 border-b border-brand-main-700 px-4 py-3">
                <Link
                    to="/sites"
                    className="rounded p-1 text-white/40 light:text-black/40 hover:text-white light:hover:text-brand-main-50 hover:bg-brand-main-600 transition-colors"
                    title="Back to sites"
                >
                    <Iconify.Icon icon="lucide:arrow-left" className="size-4" />
                </Link>
                <h2 className="text-lg font-semibold text-white light:text-brand-main-50">
                    {site.slug}
                </h2>
                <SiteStatusBadge status={site.status} />
                <div className="ml-auto flex items-center gap-2">
                    <Button variant="outline" onClick={handleCopyUrl}>
                        <div className="flex items-center gap-2">
                            <Iconify.Icon icon="lucide:copy" className="size-4" />
                            Copy URL
                        </div>
                    </Button>
                    <Button
                        variant="default"
                        onClick={() => window.open(site.url, '_blank', 'noopener,noreferrer')}
                    >
                        <div className="flex items-center gap-2">
                            <Iconify.Icon icon="lucide:external-link" className="size-4" />
                            Open site
                        </div>
                    </Button>
                </div>
            </div>

            <div className="h-full max-w-3xl space-y-4 overflow-y-auto p-4">
                {/* Overview */}
                <section className="rounded-lg border border-brand-main-700 bg-brand-main-900/50 p-4">
                    <h3 className="text-sm font-medium text-white/80 light:text-black/80 mb-3">Site</h3>
                    <dl className="grid grid-cols-[140px_1fr] gap-y-2 text-sm">
                        <dt className="text-white/45 light:text-black/45">URL</dt>
                        <dd>
                            <a
                                href={site.url}
                                target="_blank"
                                rel="noopener noreferrer"
                                className="inline-flex items-center gap-1 text-white/85 light:text-black/85 hover:text-brand-secondary-300 light:hover:text-brand-secondary-600 transition-colors font-mono text-xs"
                            >
                                {site.url}
                                <Iconify.Icon icon="lucide:external-link" className="size-3" />
                            </a>
                        </dd>
                        <dt className="text-white/45 light:text-black/45">Size</dt>
                        <dd className="text-white/85 light:text-black/85">
                            {formatBytes(site.totalBytes)} ({site.fileCount}{' '}
                            {site.fileCount === 1 ? 'file' : 'files'})
                        </dd>
                        <dt className="text-white/45 light:text-black/45">Version</dt>
                        <dd className="text-white/85 light:text-black/85">v{site.currentVersion}</dd>
                        <dt className="text-white/45 light:text-black/45">Claimed</dt>
                        <dd className="text-white/85 light:text-black/85">{site.claimed ? 'Yes' : 'No'}</dd>
                        <dt className="text-white/45 light:text-black/45">Expires</dt>
                        <dd className="text-white/85 light:text-black/85">
                            {site.expiresAt ? formatRelativeTime(site.expiresAt) : 'Permanent'}
                        </dd>
                        <dt className="text-white/45 light:text-black/45">Created</dt>
                        <dd className="text-white/85 light:text-black/85">
                            {site.createdAt ? new Date(site.createdAt).toLocaleString() : ''}
                        </dd>
                        <dt className="text-white/45 light:text-black/45">Last published</dt>
                        <dd className="text-white/85 light:text-black/85">
                            {site.lastPublishedAt ? formatRelativeTime(site.lastPublishedAt) : 'Never'}
                        </dd>
                    </dl>
                </section>

                {/* Settings */}
                <section className="rounded-lg border border-brand-main-700 bg-brand-main-900/50 p-4">
                    <h3 className="text-sm font-medium text-white/80 light:text-black/80 mb-1">Serving</h3>
                    <p className="text-xs text-white/45 light:text-black/45 mb-4 leading-relaxed">
                        Changes apply to the live site within a few seconds.
                    </p>
                    <div className="flex items-center justify-between gap-4 py-2">
                        <div>
                            <p className="text-sm text-white/85 light:text-black/85">SPA fallback</p>
                            <p className="text-xs text-white/45 light:text-black/45">
                                Serve index.html for unknown paths so client-side routing works.
                            </p>
                        </div>
                        <Switch
                            checked={site.spaFallback}
                            disabled={updateSiteMutation.isPending}
                            onCheckedChange={(checked) => handleUpdate({ spaFallback: checked })}
                        />
                    </div>
                    <div className="flex items-center justify-between gap-4 py-2">
                        <div>
                            <p className="text-sm text-white/85 light:text-black/85">Access</p>
                            <p className="text-xs text-white/45 light:text-black/45">
                                Noindex asks search engines not to index the site.
                            </p>
                        </div>
                        <Select
                            value={site.access}
                            disabled={updateSiteMutation.isPending}
                            onValueChange={(value) => handleUpdate({ access: value as SiteAccess })}
                        >
                            <SelectTrigger className="w-[140px]">
                                <SelectValue />
                            </SelectTrigger>
                            <SelectContent>
                                <SelectItem value="public">Public</SelectItem>
                                <SelectItem value="noindex">Noindex</SelectItem>
                            </SelectContent>
                        </Select>
                    </div>
                </section>

                {/* Danger zone */}
                <section className="rounded-lg border border-red-500/30 bg-brand-main-900/50 p-4">
                    <h3 className="text-sm font-medium text-red-300 light:text-red-600 mb-1">
                        Danger zone
                    </h3>
                    <p className="text-xs text-white/45 light:text-black/45 mb-4 leading-relaxed">
                        Deleting a site takes it offline immediately and removes all uploaded
                        versions. This cannot be undone.
                    </p>
                    <Button
                        variant="destructive"
                        className="bg-destructive/60 text-brand-main-100 hover:bg-destructive/90"
                        onClick={() => setDeleteConfirmOpen(true)}
                    >
                        Delete site
                    </Button>
                </section>
            </div>

            {/* Delete Confirmation Dialog */}
            <Dialog open={deleteConfirmOpen} onOpenChange={setDeleteConfirmOpen}>
                <DialogContent className="w-[500px]">
                    <DialogTitle>Delete Site</DialogTitle>
                    <DialogDescription className="text-brand-main-100">
                        Are you sure you want to delete{' '}
                        <strong className="text-brand-main-100">{site.slug}</strong>? The site goes
                        offline immediately and all uploaded versions are removed. This action
                        cannot be undone.
                    </DialogDescription>
                    <div className="flex justify-end gap-3 mt-4">
                        <Button
                            variant="outline"
                            onClick={() => setDeleteConfirmOpen(false)}
                            disabled={deleteSiteMutation.isPending}
                        >
                            Cancel
                        </Button>
                        <Button
                            variant="destructive"
                            className="bg-destructive/60 text-brand-main-100 hover:bg-destructive/90"
                            onClick={handleDelete}
                            disabled={deleteSiteMutation.isPending}
                        >
                            {deleteSiteMutation.isPending ? 'Deleting...' : 'Delete'}
                        </Button>
                    </div>
                </DialogContent>
            </Dialog>
        </div>
    )
}
