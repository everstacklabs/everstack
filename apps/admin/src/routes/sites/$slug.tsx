import {
  Clock3,
  CloudUpload,
  Copy,
  ExternalLink,
  Globe,
  Network,
  Rocket,
  Settings2,
  Trash2,
  TriangleAlert,
  type LucideIcon,
} from 'lucide-react'
import { SiteVersions } from '@/components/sites/site-versions'
import { PublishSiteDialog } from '@/components/sites/publish-site-dialog'
import {
  SkelBlock,
  SkelLine,
  SlidingTabsList,
  SlidingTabsTrigger,
} from '@everstack/ui/rows'
import { createFileRoute } from '@tanstack/react-router'
import { replayBlock } from '@/lib/replay-privacy'
import { useState, type ReactNode } from 'react'
import { z } from 'zod'
import { ui } from '@everstack/ui'
import { toast } from '@everstack/ui/components'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { formatRelativeTime } from '@everstack/utils/functions/index'
import { useDeleteSite, useSite, useUpdateSite } from '@/hooks/sites/use-sites'
import type { Site, SiteAccess } from '@/server/sites'
import { SiteStatusBadge } from '@/components/sites/site-status-badge'
import { formatBytes } from '@/utils/trace-formatters'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { PageTabsTrailing } from '@/components/layout/shell/page-tabs-trailing'
import {
  PrimaryAction,
  QuietIconButton,
} from '@/components/layout/shell/toolbar-controls'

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
  Tabs,
  TabsContent,
} = ui

const siteDetailSearchSchema = z.object({
  tab: z.enum(['overview', 'versions', 'settings']).optional().default('overview'),
})

export const Route = createFileRoute('/sites/$slug')({
  component: SiteDetailPage,
  validateSearch: siteDetailSearchSchema,
})

function LoadingValue() {
  return (
    <span className="flex h-5 items-center">
      <SkelLine className="w-16 max-w-full" />
    </span>
  )
}

function StatCard({
  label,
  value,
  mono,
}: {
  label: string
  value?: string
  mono?: boolean
}) {
  return (
    <div className="rounded border border-brand-main-600 bg-brand-main-900/50 px-4 py-3">
      <div className="text-[10px] uppercase tracking-wide text-brand-main-400">
        {label}
      </div>
      <div
        className={`mt-2 text-sm text-brand-main-50 ${
          mono ? 'font-mono' : 'font-medium'
        }`}
      >
        {value ?? <LoadingValue />}
      </div>
    </div>
  )
}

function SectionCard({
  title,
  description,
  icon: Icon,
  children,
  tone = 'default',
}: {
  title: string
  description: string
  icon: LucideIcon
  children: ReactNode
  tone?: 'default' | 'danger'
}) {
  return (
    <section
      className={`rounded border bg-brand-main-900/50 p-4 ${
        tone === 'danger' ? 'border-danger-border' : 'border-brand-main-600'
      }`}
    >
      <div className="mb-4 flex items-start gap-3">
        <div
          className={`rounded border p-2 ${
            tone === 'danger'
              ? 'border-danger-border bg-danger-surface text-danger'
              : 'border-brand-main-600 bg-brand-main-800/70 text-brand-main-300'
          }`}
        >
          <Icon aria-hidden className="size-4" />
        </div>
        <div>
          <div
            className={`text-sm font-medium ${
              tone === 'danger' ? 'text-danger' : 'text-brand-main-50'
            }`}
          >
            {title}
          </div>
          <div className="text-xs text-brand-main-300">{description}</div>
        </div>
      </div>
      {children}
    </section>
  )
}

function ConfigField({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 items-start justify-between gap-3 rounded border border-brand-main-600 bg-brand-main-900/50 px-3 py-2.5">
      <div className="shrink-0 text-[10px] uppercase tracking-wide text-brand-main-400">
        {label}
      </div>
      <div className="min-w-0 text-right text-sm text-brand-main-100">
        {children ?? <LoadingValue />}
      </div>
    </div>
  )
}

function StatusPill({ children }: { children: ReactNode }) {
  return (
    <span className="inline-flex items-center rounded-full border border-brand-main-500/25 bg-brand-main-800/70 px-2.5 py-1 text-[11px] font-medium text-brand-main-100">
      {children}
    </span>
  )
}

function SiteOverview({
  site,
  publishCommand,
  onCopyPublishCommand,
}: {
  site?: Site
  publishCommand?: string
  onCopyPublishCommand: () => void
}) {
  return (
    <div
      className="h-full overflow-y-auto px-4 py-4"
      {...(!site && { role: 'status', 'aria-label': 'Loading site' })}
    >
      <div className="flex flex-col gap-4">
        <section className="relative overflow-hidden rounded border border-brand-main-600 bg-brand-main-900/50 p-5">
          <div className="relative flex flex-col gap-6 xl:flex-row xl:items-start xl:justify-between">
            <div className="min-w-0 max-w-2xl space-y-4">
              <div className="flex items-center gap-3">
                <div className="flex size-12 shrink-0 items-center justify-center rounded border border-brand-main-600 bg-brand-main-800/80">
                  <div className="flex size-7 items-center justify-center rounded bg-brand-main-700 text-brand-main-200">
                    <Globe aria-hidden className="size-4" />
                  </div>
                </div>
                <div className="min-w-0">
                  <div className="flex items-center gap-2 text-[10px] uppercase tracking-wide text-brand-main-300">
                    <Rocket aria-hidden className="size-3.5" />
                    Site overview
                  </div>
                  <h1 className="mt-1 truncate text-2xl font-semibold tracking-tight text-brand-main-50">
                    {site?.slug ?? (
                      <span className="flex h-8 items-center">
                        <SkelLine className="h-5 w-32" />
                      </span>
                    )}
                  </h1>
                </div>
              </div>

              {site ? (
                <a
                  {...replayBlock}
                  href={site.url}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex max-w-full items-center gap-1.5 font-mono text-sm text-brand-main-300 transition-colors hover:text-brand-main-100"
                >
                  <span className="truncate">{site.url}</span>
                  <ExternalLink aria-hidden className="size-3.5 shrink-0" />
                </a>
              ) : (
                <span className="flex h-5 items-center">
                  <SkelLine className="w-56 max-w-full" />
                </span>
              )}

              <div className="flex flex-wrap gap-2">
                {site ? (
                  <>
                    <SiteStatusBadge status={site.status} />
                    <StatusPill>Production</StatusPill>
                    <StatusPill>
                      {site.spaFallback ? 'SPA fallback' : 'Static routing'}
                    </StatusPill>
                    <StatusPill>
                      {site.access === 'noindex' ? 'No index' : 'Indexable'}
                    </StatusPill>
                  </>
                ) : (
                  <SkelBlock className="h-7 w-72 max-w-full" />
                )}
              </div>
            </div>

            <div className="grid gap-3 sm:grid-cols-2 xl:min-w-[340px] xl:max-w-[380px]">
              <StatCard
                label="Live version"
                value={site && `v${site.currentVersion}`}
                mono
              />
              <StatCard label="Files" value={site?.fileCount.toLocaleString()} />
              <StatCard
                label="Storage"
                value={site && formatBytes(site.totalBytes)}
              />
              <StatCard
                label="Published"
                value={
                  site &&
                  (site.lastPublishedAt
                    ? formatRelativeTime(site.lastPublishedAt)
                    : 'Never')
                }
              />
            </div>
          </div>
        </section>

        <div className="grid gap-4 xl:grid-cols-[1.15fr_0.85fr]">
          <SectionCard
            title="Production deployment"
            description="The immutable version currently receiving traffic."
            icon={Rocket}
          >
            <div className="grid gap-3 md:grid-cols-2">
              <ConfigField label="Version">
                {site && <span className="font-mono">v{site.currentVersion}</span>}
              </ConfigField>
              <ConfigField label="Status">
                {site && <SiteStatusBadge status={site.status} />}
              </ConfigField>
              <ConfigField label="Domain">
                {site && (
                  <a
                    {...replayBlock}
                    href={site.url}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex max-w-full items-center gap-1 font-mono text-xs text-brand-main-100 hover:text-brand-main-50"
                  >
                    <span className="truncate">
                      {site.url.replace(/^https?:\/\//, '')}
                    </span>
                    <ExternalLink aria-hidden className="size-3 shrink-0" />
                  </a>
                )}
              </ConfigField>
              <ConfigField label="Published">
                {site &&
                  (site.lastPublishedAt
                    ? new Date(site.lastPublishedAt).toLocaleString()
                    : 'Never')}
              </ConfigField>
            </div>
          </SectionCard>

          <SectionCard
            title="Delivery profile"
            description="How this site is served and retained."
            icon={Network}
          >
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-1">
              <ConfigField label="Routing">
                {site && (site.spaFallback ? 'SPA fallback' : 'Static')}
              </ConfigField>
              <ConfigField label="Indexing">
                {site && (site.access === 'noindex' ? 'No index' : 'Public')}
              </ConfigField>
              <ConfigField label="Ownership">
                {site && (site.claimed ? 'Organization' : 'Anonymous')}
              </ConfigField>
              <ConfigField label="Retention">
                {site &&
                  (site.expiresAt
                    ? `Expires ${formatRelativeTime(site.expiresAt)}`
                    : 'Permanent')}
              </ConfigField>
            </div>
          </SectionCard>
        </div>

        <SectionCard
          title="Publish a new version"
          description="Deploy this project again without changing its production domain."
          icon={CloudUpload}
        >
          <div className="flex items-center gap-2 rounded border border-brand-main-600 bg-brand-main-950/70 p-1.5 pl-3">
            <code className="min-w-0 flex-1 truncate font-mono text-xs text-brand-main-100">
              {publishCommand ?? <SkelLine className="w-48 max-w-full" />}
            </code>
            {site ? (
              <Button
                variant="ghost"
                size="sm"
                className="h-7 shrink-0 px-2"
                onClick={onCopyPublishCommand}
              >
                <Copy aria-hidden className="size-3.5" />
                Copy
              </Button>
            ) : (
              <SkelBlock className="h-7 w-16 shrink-0" />
            )}
          </div>
          <p className="mt-2 text-xs leading-relaxed text-brand-main-300">
            The new version is activated atomically after every uploaded file has
            been verified.
          </p>
        </SectionCard>
      </div>
    </div>
  )
}

function SiteSettings({
  site,
  updatePending,
  onUpdate,
  onDelete,
}: {
  site?: Site
  updatePending: boolean
  onUpdate: (changes: { spaFallback?: boolean; access?: SiteAccess }) => void
  onDelete: () => void
}) {
  return (
    <div
      className="h-full overflow-y-auto px-4 py-4"
      {...(!site && { role: 'status', 'aria-label': 'Loading site' })}
    >
      <div className="flex flex-col gap-4">
        <SectionCard
          title="Serving"
          description="Control routing and crawler behavior at the serving edge."
          icon={Settings2}
        >
          <div className="divide-y divide-brand-main-700/60 rounded border border-brand-main-600 bg-brand-main-950/40">
            <div className="flex items-center justify-between gap-4 px-3 py-3">
              <div>
                <p className="text-sm text-brand-main-100">SPA fallback</p>
                <p className="mt-0.5 text-xs text-brand-main-300">
                  Serve index.html for unknown document routes. Missing assets still
                  return 404.
                </p>
              </div>
              {site ? (
                <Switch
                  aria-label="SPA fallback"
                  checked={site.spaFallback}
                  disabled={updatePending}
                  onCheckedChange={(checked) => onUpdate({ spaFallback: checked })}
                />
              ) : (
                <SkelBlock className="h-5 w-8 shrink-0" />
              )}
            </div>
            <div className="flex items-center justify-between gap-4 px-3 py-3">
              <div>
                <p className="text-sm text-brand-main-100">Search indexing</p>
                <p className="mt-0.5 text-xs text-brand-main-300">
                  No index adds a crawler directive while keeping the URL public.
                </p>
              </div>
              {site ? (
                <Select
                  value={site.access}
                  disabled={updatePending}
                  onValueChange={(value) =>
                    onUpdate({ access: value as SiteAccess })
                  }
                >
                  <SelectTrigger
                    aria-label="Search indexing"
                    className="h-8 w-[140px] bg-brand-main-900/60 text-xs"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="public">Public</SelectItem>
                    <SelectItem value="noindex">No index</SelectItem>
                  </SelectContent>
                </Select>
              ) : (
                <SkelBlock className="h-8 w-[140px] max-w-[40%]" />
              )}
            </div>
          </div>
        </SectionCard>

        <SectionCard
          title="Lifecycle"
          description="Ownership and retention for this project."
          icon={Clock3}
        >
          <div className="grid gap-3 sm:grid-cols-3">
            <ConfigField label="Ownership">
              {site && (site.claimed ? 'Organization' : 'Anonymous')}
            </ConfigField>
            <ConfigField label="Created">
              {site &&
                (site.createdAt
                  ? new Date(site.createdAt).toLocaleDateString()
                  : 'Unknown')}
            </ConfigField>
            <ConfigField label="Retention">
              {site &&
                (site.expiresAt
                  ? `Expires ${formatRelativeTime(site.expiresAt)}`
                  : 'Permanent')}
            </ConfigField>
          </div>
        </SectionCard>

        <SectionCard
          title="Delete site"
          description="Take the domain offline and remove every uploaded version."
          icon={Trash2}
          tone="danger"
        >
          {site ? (
            <Button
              variant="destructive"
              className="bg-destructive/60 text-brand-main-100 hover:bg-destructive/90"
              onClick={onDelete}
            >
              Delete site
            </Button>
          ) : (
            <SkelBlock className="h-8 w-24" />
          )}
        </SectionCard>
      </div>
    </div>
  )
}

function SiteTabs({
  actions,
  children,
}: {
  actions?: ReactNode
  children: ReactNode
}) {
  const { tab } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <Tabs
      value={tab}
      onValueChange={(value) =>
        navigate({ search: { tab: value as typeof tab }, replace: true })
      }
      className="flex min-h-0 flex-1 flex-col overflow-hidden"
    >
      <PageToolbar>
        <SlidingTabsList>
          <SlidingTabsTrigger value="overview">Overview</SlidingTabsTrigger>
          <SlidingTabsTrigger value="versions">Deployments</SlidingTabsTrigger>
          <SlidingTabsTrigger value="settings">Settings</SlidingTabsTrigger>
        </SlidingTabsList>
      </PageToolbar>
      {actions && (
        <PageTabsTrailing>
          <div className="flex items-center gap-1.5 max-sm:gap-0.5">{actions}</div>
        </PageTabsTrailing>
      )}
      <div className="min-h-0 flex-1 overflow-hidden">{children}</div>
    </Tabs>
  )
}

function SiteDetailPage() {
  const { slug } = Route.useParams()
  const navigate = Route.useNavigate()
  const { data: site, isLoading, error, refetch, isFetching } = useSite(slug)
  const updateSiteMutation = useUpdateSite()
  const deleteSiteMutation = useDeleteSite()
  const [deleteConfirmOpen, setDeleteConfirmOpen] = useState(false)

  if (error) {
    return (
      <ListError
        title="Could not load this site"
        error={error}
        onRetry={refetch}
        retrying={isFetching}
      >
        <Button variant="outline" onClick={() => navigate({ to: '/sites' })}>
          Back to sites
        </Button>
      </ListError>
    )
  }

  if (!site && !isLoading) {
    return (
      <ListEmpty
        icon={TriangleAlert}
        title="Site not found"
        action={
          <Button variant="outline" onClick={() => navigate({ to: '/sites' })}>
            Back to sites
          </Button>
        }
      >
        The site may have been deleted or you may not have access.
      </ListEmpty>
    )
  }

  const handleUpdate = (changes: { spaFallback?: boolean; access?: SiteAccess }) => {
    if (!site) return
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
    if (!site) return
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

  const copyURL = async () => {
    if (!site) return
    try {
      await copyToClipboard(site.url)
      toast.success('URL copied to clipboard')
    } catch {
      toast.error('Failed to copy URL')
    }
  }

  const publishCommand =
    site &&
    `evs sites deploy ./dist --name ${site.slug}${
      site.spaFallback ? ' --spa' : ''
    }${site.access === 'noindex' ? ' --noindex' : ''}`

  const copyPublishCommand = async () => {
    if (!publishCommand) return
    try {
      await copyToClipboard(publishCommand)
      toast.success('Publish command copied')
    } catch {
      toast.error('Could not copy the command')
    }
  }

  return (
    <div className="flex h-full w-full flex-col">
      <SiteTabs
        actions={
          site && (
            <>
              <PublishSiteDialog
                site={site}
                variant="outline"
                size="sm"
                className="h-7 max-xl:size-7 max-xl:p-0"
              />
              <QuietIconButton
                label="Copy URL"
                icon={<Copy aria-hidden className="size-3.5" />}
                onClick={copyURL}
              />
              <PrimaryAction
                compact
                label="Open site"
                className="h-7"
                icon={<ExternalLink aria-hidden />}
                onClick={() =>
                  window.open(site.url, '_blank', 'noopener,noreferrer')
                }
              />
            </>
          )
        }
      >
        <TabsContent
          value="overview"
          className="flex h-full flex-col overflow-hidden"
        >
          <SiteOverview
            site={site}
            publishCommand={publishCommand}
            onCopyPublishCommand={copyPublishCommand}
          />
        </TabsContent>
        <TabsContent value="versions" className="h-full overflow-auto">
          <SiteVersions key={site?.id} site={site} />
        </TabsContent>
        <TabsContent
          value="settings"
          className="flex h-full flex-col overflow-hidden"
        >
          <SiteSettings
            site={site}
            updatePending={updateSiteMutation.isPending}
            onUpdate={handleUpdate}
            onDelete={() => setDeleteConfirmOpen(true)}
          />
        </TabsContent>
      </SiteTabs>

      {site && (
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
      )}
    </div>
  )
}
