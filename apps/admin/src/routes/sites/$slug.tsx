import { createFileRoute, Link, useNavigate } from '@tanstack/react-router'
import { useState, type ReactNode } from 'react'
import { ui } from '@everstack/ui'
import { Loader, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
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

function StatCard({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="rounded border border-brand-main-600 bg-brand-main-900/50 px-4 py-3">
      <div className="text-[10px] uppercase tracking-wide text-white/40 light:text-black/40">
        {label}
      </div>
      <div className="mt-2 text-sm font-medium text-white light:text-brand-main-50">
        {children}
      </div>
    </div>
  )
}

function Section({
  title,
  description,
  icon,
  children,
  tone = 'default',
}: {
  title: string
  description: string
  icon: string
  children: ReactNode
  tone?: 'default' | 'danger'
}) {
  return (
    <section
      className={`rounded border bg-brand-main-900/50 p-4 ${
        tone === 'danger' ? 'border-red-500/25' : 'border-brand-main-600'
      }`}
    >
      <div className="mb-4 flex items-start gap-3">
        <div
          className={`rounded border p-2 ${
            tone === 'danger'
              ? 'border-red-500/25 bg-red-500/10 text-red-300 light:text-red-600'
              : 'border-brand-secondary-500/30 bg-brand-secondary-600/15 text-brand-secondary-300'
          }`}
        >
          <Iconify.Icon icon={icon} className="size-4" />
        </div>
        <div>
          <h2
            className={`text-sm font-medium ${
              tone === 'danger'
                ? 'text-red-300 light:text-red-600'
                : 'text-white light:text-brand-main-50'
            }`}
          >
            {title}
          </h2>
          <p className="text-xs text-white/50 light:text-black/50">
            {description}
          </p>
        </div>
      </div>
      {children}
    </section>
  )
}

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
      <div className="flex h-full w-full flex-col items-center justify-center gap-3 px-6 text-center">
        <div className="flex size-10 items-center justify-center rounded border border-red-500/25 bg-red-500/10 text-red-300 light:text-red-600">
          <Iconify.Icon icon="lucide:triangle-alert" className="size-5" />
        </div>
        <div>
          <p className="text-sm font-medium text-white light:text-brand-main-50">
            Site could not be loaded
          </p>
          <p className="mt-1 max-w-lg text-xs text-white/45 light:text-black/50">
            {error?.message ?? 'The requested site was not found.'}
          </p>
        </div>
        <Button variant="outline" asChild>
          <Link to="/sites">Back to sites</Link>
        </Button>
      </div>
    )
  }

  const handleUpdate = (changes: {
    spaFallback?: boolean
    access?: SiteAccess
  }) => {
    updateSiteMutation.mutate(
      { slug: site.slug, ...changes },
      {
        onSuccess: () => toast.success('Site settings updated'),
        onError: (updateError) =>
          toast.error(`Update failed: ${updateError.message}`),
      },
    )
  }

  const handleDelete = async () => {
    try {
      await deleteSiteMutation.mutateAsync(site.slug)
      setDeleteConfirmOpen(false)
      toast.success('Site deleted')
      navigate({ to: '/sites' })
    } catch (deleteError) {
      console.error('Failed to delete site:', deleteError)
      toast.error('Failed to delete site')
    }
  }

  return (
    <div className="h-full w-full overflow-y-auto">
      <div className="mx-auto w-full max-w-5xl space-y-4 p-4">
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
          <StatCard label="Status">
            <SiteStatusBadge status={site.status} />
          </StatCard>
          <StatCard label="Live version">
            <span className="font-mono">v{site.currentVersion}</span>
          </StatCard>
          <StatCard label="Storage">{formatBytes(site.totalBytes)}</StatCard>
          <StatCard label="Files">
            <span className="tabular-nums">{site.fileCount}</span>
          </StatCard>
        </div>

        <div className="grid items-start gap-4 lg:grid-cols-[minmax(0,1.55fr)_minmax(280px,1fr)]">
          <div className="space-y-4">
            <Section
              title="Deployment"
              description="The active static artifact and its public endpoint."
              icon="lucide:globe-2"
            >
              <div className="divide-y divide-brand-main-700/60 rounded border border-brand-main-700 bg-brand-main-950/40">
                <div className="grid gap-1 px-3 py-3 sm:grid-cols-[120px_minmax(0,1fr)] sm:items-center">
                  <span className="text-[10px] uppercase tracking-wide text-white/40 light:text-black/40">
                    Domain
                  </span>
                  <a
                    href={site.url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex min-w-0 items-center gap-1 font-mono text-xs text-brand-secondary-200 transition-colors hover:text-white light:text-brand-secondary-700"
                  >
                    <span className="truncate">{site.url}</span>
                    <Iconify.Icon
                      icon="lucide:external-link"
                      className="size-3 shrink-0"
                    />
                  </a>
                </div>
                <div className="grid gap-1 px-3 py-3 sm:grid-cols-[120px_minmax(0,1fr)] sm:items-center">
                  <span className="text-[10px] uppercase tracking-wide text-white/40 light:text-black/40">
                    Published
                  </span>
                  <span className="text-xs text-brand-main-100">
                    {site.lastPublishedAt
                      ? formatRelativeTime(site.lastPublishedAt)
                      : 'Never'}
                  </span>
                </div>
              </div>
            </Section>

            <Section
              title="Serving"
              description="Changes are projected to the serving edge within a few seconds."
              icon="lucide:settings-2"
            >
              <div className="divide-y divide-brand-main-700/60 rounded border border-brand-main-700 bg-brand-main-950/40">
                <div className="flex items-center justify-between gap-4 px-3 py-3">
                  <div>
                    <p className="text-sm text-white/85 light:text-black/85">
                      SPA fallback
                    </p>
                    <p className="mt-0.5 text-xs text-white/45 light:text-black/45">
                      Serve index.html for unknown document routes. Missing
                      assets still return 404.
                    </p>
                  </div>
                  <Switch
                    checked={site.spaFallback}
                    disabled={updateSiteMutation.isPending}
                    onCheckedChange={(checked) =>
                      handleUpdate({ spaFallback: checked })
                    }
                  />
                </div>
                <div className="flex items-center justify-between gap-4 px-3 py-3">
                  <div>
                    <p className="text-sm text-white/85 light:text-black/85">
                      Search indexing
                    </p>
                    <p className="mt-0.5 text-xs text-white/45 light:text-black/45">
                      No index adds a crawler directive while keeping the URL
                      public.
                    </p>
                  </div>
                  <Select
                    value={site.access}
                    disabled={updateSiteMutation.isPending}
                    onValueChange={(value) =>
                      handleUpdate({ access: value as SiteAccess })
                    }
                  >
                    <SelectTrigger className="h-8 w-[140px] bg-brand-main-900/60 text-xs">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectItem value="public">Public</SelectItem>
                      <SelectItem value="noindex">No index</SelectItem>
                    </SelectContent>
                  </Select>
                </div>
              </div>
            </Section>
          </div>

          <div className="space-y-4">
            <Section
              title="Lifecycle"
              description="Ownership and retention for this deployment."
              icon="lucide:clock-3"
            >
              <dl className="space-y-3 text-xs">
                <div className="flex items-center justify-between gap-3">
                  <dt className="text-white/45 light:text-black/45">
                    Ownership
                  </dt>
                  <dd className="text-right text-brand-main-100">
                    {site.claimed ? 'Claimed' : 'Anonymous'}
                  </dd>
                </div>
                <div className="flex items-center justify-between gap-3">
                  <dt className="text-white/45 light:text-black/45">Created</dt>
                  <dd className="text-right text-brand-main-100">
                    {site.createdAt
                      ? new Date(site.createdAt).toLocaleString()
                      : 'Unknown'}
                  </dd>
                </div>
                <div className="flex items-center justify-between gap-3">
                  <dt className="text-white/45 light:text-black/45">
                    Retention
                  </dt>
                  <dd className="text-right text-brand-main-100">
                    {site.expiresAt
                      ? `Expires ${formatRelativeTime(site.expiresAt)}`
                      : 'Permanent'}
                  </dd>
                </div>
              </dl>
            </Section>

            <Section
              title="Delete site"
              description="Take the domain offline and remove every uploaded version."
              icon="lucide:trash-2"
              tone="danger"
            >
              <Button
                variant="destructive"
                className="bg-destructive/60 text-brand-main-100 hover:bg-destructive/90"
                onClick={() => setDeleteConfirmOpen(true)}
              >
                Delete site
              </Button>
            </Section>
          </div>
        </div>
      </div>

      <Dialog open={deleteConfirmOpen} onOpenChange={setDeleteConfirmOpen}>
        <DialogContent className="w-[500px]">
          <DialogTitle>Delete site</DialogTitle>
          <DialogDescription className="text-brand-main-100">
            Delete <strong className="text-brand-main-100">{site.slug}</strong>?
            The domain goes offline immediately and every uploaded version is
            removed. This action cannot be undone.
          </DialogDescription>
          <div className="mt-4 flex justify-end gap-3">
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
