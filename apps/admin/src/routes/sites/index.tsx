import { createFileRoute, Link } from '@tanstack/react-router'
import { useMemo, useState } from 'react'
import { ui } from '@everstack/ui'
import { Button, Loader, toast } from '@everstack/ui/components'
import { Iconify } from '@everstack/ui/icons'
import { copyToClipboard } from '@everstack/utils/functions/clipboard'
import { formatRelativeTime } from '@everstack/utils/functions/index'
import { useSites } from '@/hooks/sites/use-sites'
import type { Site } from '@/server/sites'
import { SiteStatusBadge } from '@/components/sites/site-status-badge'
import {
  filterCustomerSites,
  summarizeCustomerSites,
  type CustomerSiteStatusFilter,
} from '@/components/sites/customer-sites-model'
import { formatBytes } from '@/utils/trace-formatters'

const {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogTitle,
  Input,
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} = ui

export const Route = createFileRoute('/sites/')({
  component: SitesPage,
})

function SummaryCard({
  icon,
  label,
  value,
  detail,
}: {
  icon: string
  label: string
  value: string
  detail: string
}) {
  return (
    <div className="rounded-lg border border-brand-main-700/70 bg-brand-main-900/45 px-4 py-3.5 shadow-sm">
      <div className="flex items-center gap-2 text-[11px] font-medium text-white/45 light:text-black/50">
        <Iconify.Icon icon={icon} className="size-3.5" />
        {label}
      </div>
      <div className="mt-2 text-xl font-semibold tracking-tight text-white light:text-brand-main-50">
        {value}
      </div>
      <p className="mt-0.5 text-[11px] text-white/35 light:text-black/45">
        {detail}
      </p>
    </div>
  )
}

function PublishSiteButton({ prominent = false }: { prominent?: boolean }) {
  const [open, setOpen] = useState(false)
  const command = 'evs sites publish ./dist'

  const copyCommand = async () => {
    try {
      await copyToClipboard(command)
      toast.success('Publish command copied')
    } catch {
      toast.error('Could not copy the command')
    }
  }

  return (
    <>
      <Button
        variant={prominent ? 'default' : 'outline'}
        size={prominent ? 'default' : 'sm'}
        className="gap-2"
        onClick={() => setOpen(true)}
      >
        <Iconify.Icon icon="lucide:upload-cloud" className="size-4" />
        Publish site
      </Button>

      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent className="w-[min(560px,calc(100vw-2rem))]">
          <DialogTitle>Publish a static site</DialogTitle>
          <DialogDescription className="text-brand-main-100">
            Ship a prebuilt directory from an authenticated Everstack CLI
            context. Each publish creates a new immutable version and moves the
            production URL to it.
          </DialogDescription>

          <ol className="mt-5 space-y-4">
            <li className="grid grid-cols-[24px_minmax(0,1fr)] gap-3">
              <span className="flex size-6 items-center justify-center rounded-full border border-brand-main-600 bg-brand-main-800 text-[10px] font-semibold text-brand-secondary-200">
                1
              </span>
              <div>
                <p className="text-sm font-medium text-white light:text-brand-main-50">
                  Build your site
                </p>
                <p className="mt-0.5 text-xs leading-relaxed text-white/45 light:text-black/50">
                  Generate a static output directory such as dist, build, or
                  out.
                </p>
              </div>
            </li>
            <li className="grid grid-cols-[24px_minmax(0,1fr)] gap-3">
              <span className="flex size-6 items-center justify-center rounded-full border border-brand-main-600 bg-brand-main-800 text-[10px] font-semibold text-brand-secondary-200">
                2
              </span>
              <div>
                <p className="text-sm font-medium text-white light:text-brand-main-50">
                  Publish the directory
                </p>
                <div className="mt-2 flex items-center gap-2 rounded-md border border-brand-main-600 bg-brand-main-950/80 p-1.5 pl-3">
                  <code className="min-w-0 flex-1 truncate font-mono text-xs text-brand-secondary-200 light:text-brand-secondary-700">
                    {command}
                  </code>
                  <Button
                    variant="ghost"
                    size="sm"
                    className="h-7 shrink-0 px-2"
                    onClick={copyCommand}
                  >
                    <Iconify.Icon icon="lucide:copy" className="size-3.5" />
                    Copy
                  </Button>
                </div>
                <p className="mt-1.5 font-mono text-[10px] text-white/35 light:text-black/45">
                  Add --slug my-site, --spa, or --noindex when needed.
                </p>
              </div>
            </li>
            <li className="grid grid-cols-[24px_minmax(0,1fr)] gap-3">
              <span className="flex size-6 items-center justify-center rounded-full border border-brand-main-600 bg-brand-main-800 text-[10px] font-semibold text-brand-secondary-200">
                3
              </span>
              <div>
                <p className="text-sm font-medium text-white light:text-brand-main-50">
                  Open the production URL
                </p>
                <p className="mt-0.5 text-xs leading-relaxed text-white/45 light:text-black/50">
                  The CLI prints the live evs.run domain. This dashboard picks
                  up the deployment automatically.
                </p>
              </div>
            </li>
          </ol>

          <div className="mt-5 flex justify-end">
            <Button variant="outline" onClick={() => setOpen(false)}>
              Done
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </>
  )
}

function SiteProjectCard({ site }: { site: Site }) {
  return (
    <Link
      to="/sites/$slug"
      params={{ slug: site.slug }}
      aria-label={`Open ${site.slug}`}
      className="group block overflow-hidden rounded-lg border border-brand-main-700/70 bg-brand-main-900/45 shadow-sm outline-none transition-all hover:-translate-y-px hover:border-brand-main-500 hover:bg-brand-main-900/70 hover:shadow-lg hover:shadow-black/10 focus-visible:ring-2 focus-visible:ring-brand-secondary-500/60"
    >
      <div className="flex items-start gap-3 p-4">
        <div className="flex size-10 shrink-0 items-center justify-center rounded-lg border border-brand-main-600 bg-brand-main-950/70 text-brand-secondary-300 shadow-inner">
          <Iconify.Icon icon="lucide:globe-2" className="size-4.5" />
        </div>

        <div className="min-w-0 flex-1">
          <div className="flex min-w-0 items-center gap-2">
            <h2 className="truncate text-sm font-semibold text-white transition-colors group-hover:text-brand-secondary-200 light:text-brand-main-50 light:group-hover:text-brand-secondary-700">
              {site.slug}
            </h2>
            <SiteStatusBadge status={site.status} />
          </div>
          <span className="mt-1 inline-flex max-w-full items-center gap-1 font-mono text-[11px] text-white/45 light:text-black/50">
            <span className="truncate">
              {site.url.replace(/^https?:\/\//, '')}
            </span>
          </span>
        </div>

        <Iconify.Icon
          icon="lucide:chevron-right"
          className="mt-1 size-4 shrink-0 text-white/20 transition-all group-hover:translate-x-0.5 group-hover:text-white/55 light:text-black/25"
        />
      </div>

      <div className="border-y border-brand-main-700/55 bg-brand-main-950/25 px-4 py-3">
        <div className="flex items-center justify-between gap-3">
          <div className="flex min-w-0 items-center gap-2">
            <span
              className={`size-1.5 shrink-0 rounded-full ${
                site.status === 'active'
                  ? 'bg-emerald-400 shadow-[0_0_8px_rgba(52,211,153,0.45)]'
                  : site.status === 'disabled'
                    ? 'bg-red-400'
                    : 'bg-amber-400'
              }`}
            />
            <span className="text-[11px] font-medium text-white/70 light:text-black/70">
              Production
            </span>
            <span className="font-mono text-[10px] text-white/30 light:text-black/40">
              v{site.currentVersion}
            </span>
          </div>
          <span className="shrink-0 text-[11px] text-white/40 light:text-black/45">
            {site.lastPublishedAt
              ? formatRelativeTime(site.lastPublishedAt)
              : 'Not published'}
          </span>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-4 py-3 text-[10px] text-white/40 light:text-black/45">
        <span className="inline-flex items-center gap-1.5">
          <Iconify.Icon icon="lucide:files" className="size-3" />
          {site.fileCount.toLocaleString()} files
        </span>
        <span className="inline-flex items-center gap-1.5">
          <Iconify.Icon icon="lucide:hard-drive" className="size-3" />
          {formatBytes(site.totalBytes)}
        </span>
        <span className="inline-flex items-center gap-1.5">
          <Iconify.Icon icon="lucide:route" className="size-3" />
          {site.spaFallback ? 'SPA routing' : 'Static routing'}
        </span>
        <span className="ml-auto inline-flex items-center gap-1.5">
          <Iconify.Icon
            icon={
              site.access === 'noindex' ? 'lucide:eye-off' : 'lucide:search'
            }
            className="size-3"
          />
          {site.access === 'noindex' ? 'No index' : 'Indexable'}
        </span>
      </div>
    </Link>
  )
}

function SitesPage() {
  const { data: sites = [], isLoading, isFetching, error, refetch } = useSites()
  const [search, setSearch] = useState('')
  const [status, setStatus] = useState<CustomerSiteStatusFilter>('all')

  const sortedSites = useMemo(
    () => filterCustomerSites(sites, search, status),
    [search, sites, status],
  )

  const { activeSites, totalBytes, latestPublish } = useMemo(
    () => summarizeCustomerSites(sites),
    [sites],
  )

  if (isLoading) {
    return (
      <div className="flex h-full w-full items-center justify-center text-white/70 light:text-black/70">
        <Loader loaderText="Loading your sites..." />
      </div>
    )
  }

  if (error) {
    return (
      <div className="flex h-full w-full flex-col items-center justify-center gap-3 px-6 text-center">
        <div className="flex size-10 items-center justify-center rounded-lg border border-red-500/25 bg-red-500/10 text-red-300 light:text-red-600">
          <Iconify.Icon icon="lucide:triangle-alert" className="size-5" />
        </div>
        <div>
          <p className="text-sm font-medium text-white light:text-brand-main-50">
            Your sites could not be loaded
          </p>
          <p className="mt-1 max-w-lg text-xs text-white/45 light:text-black/50">
            {error.message}
          </p>
        </div>
        <Button variant="outline" size="sm" onClick={() => refetch()}>
          Try again
        </Button>
      </div>
    )
  }

  return (
    <div className="h-full w-full overflow-y-auto">
      <main className="mx-auto w-full max-w-[1440px] px-4 py-5 sm:px-6 lg:px-8 lg:py-7">
        <header className="flex flex-col gap-4 sm:flex-row sm:items-end sm:justify-between">
          <div>
            <p className="font-mono text-[10px] uppercase tracking-[0.18em] text-brand-secondary-300/75 light:text-brand-secondary-700">
              evs.run hosting
            </p>
            <h1 className="mt-1.5 text-2xl font-semibold tracking-tight text-white light:text-brand-main-50">
              Your sites
            </h1>
            <p className="mt-1 max-w-xl text-sm leading-relaxed text-white/45 light:text-black/50">
              Production static sites published by your organization, with their
              live domains and latest deployment state.
            </p>
          </div>
          <div className="flex items-center gap-2">
            <Button
              variant="outline"
              size="sm"
              disabled={isFetching}
              onClick={() => refetch()}
              className="gap-1.5"
            >
              <Iconify.Icon
                icon="lucide:refresh-cw"
                className={`size-3.5 ${isFetching ? 'animate-spin' : ''}`}
              />
              Refresh
            </Button>
            <PublishSiteButton prominent />
          </div>
        </header>

        {sites.length === 0 ? (
          <section className="mt-8 overflow-hidden rounded-xl border border-brand-main-700/70 bg-brand-main-900/40">
            <div className="relative flex min-h-[420px] flex-col items-center justify-center px-6 py-12 text-center">
              <div className="pointer-events-none absolute inset-0 bg-[radial-gradient(circle_at_50%_15%,rgba(139,120,255,0.11),transparent_42%)]" />
              <div className="relative flex size-14 items-center justify-center rounded-xl border border-brand-main-600 bg-brand-main-950/80 text-brand-secondary-300 shadow-xl shadow-black/15">
                <Iconify.Icon icon="lucide:panel-top" className="size-6" />
              </div>
              <h2 className="relative mt-5 text-lg font-semibold text-white light:text-brand-main-50">
                Publish your first site
              </h2>
              <p className="relative mt-2 max-w-md text-sm leading-relaxed text-white/45 light:text-black/50">
                Deploy a static build from the CLI. You will get a production
                evs.run domain immediately, and the site will appear here for
                your team to manage.
              </p>
              <div className="relative mt-5">
                <PublishSiteButton prominent />
              </div>
              <div className="relative mt-7 flex flex-wrap items-center justify-center gap-x-5 gap-y-2 text-[11px] text-white/35 light:text-black/45">
                <span className="inline-flex items-center gap-1.5">
                  <Iconify.Icon
                    icon="lucide:shield-check"
                    className="size-3.5"
                  />
                  HTTPS included
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <Iconify.Icon icon="lucide:rotate-ccw" className="size-3.5" />
                  Immutable versions
                </span>
                <span className="inline-flex items-center gap-1.5">
                  <Iconify.Icon icon="lucide:globe-2" className="size-3.5" />
                  Served at the edge
                </span>
              </div>
            </div>
          </section>
        ) : (
          <>
            <section className="mt-7 grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
              <SummaryCard
                icon="lucide:panels-top-left"
                label="Sites"
                value={sites.length.toLocaleString()}
                detail="Owned by this organization"
              />
              <SummaryCard
                icon="lucide:circle-check-big"
                label="Production"
                value={activeSites.toLocaleString()}
                detail="Currently serving traffic"
              />
              <SummaryCard
                icon="lucide:hard-drive"
                label="Stored assets"
                value={formatBytes(totalBytes)}
                detail="Across current deployments"
              />
              <SummaryCard
                icon="lucide:history"
                label="Latest publish"
                value={
                  latestPublish ? formatRelativeTime(latestPublish) : 'None yet'
                }
                detail="Most recent production update"
              />
            </section>

            <section className="mt-7">
              <div className="flex flex-col gap-3 border-b border-brand-main-700/60 pb-3 sm:flex-row sm:items-center">
                <div className="relative min-w-[220px] flex-1 sm:max-w-sm">
                  <Iconify.Icon
                    icon="lucide:search"
                    className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-white/35 light:text-black/35"
                  />
                  <Input
                    value={search}
                    onChange={(event) => setSearch(event.target.value)}
                    placeholder="Search sites or domains"
                    aria-label="Search sites"
                    className="h-9 border-brand-main-700 bg-brand-main-900/60 pl-8 text-xs"
                  />
                </div>
                <Select
                  value={status}
                  onValueChange={(value) =>
                    setStatus(value as CustomerSiteStatusFilter)
                  }
                >
                  <SelectTrigger className="h-9 w-full bg-brand-main-900/60 text-xs sm:w-[145px]">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="all">All statuses</SelectItem>
                    <SelectItem value="active">Active</SelectItem>
                    <SelectItem value="disabled">Disabled</SelectItem>
                    <SelectItem value="expired">Expired</SelectItem>
                  </SelectContent>
                </Select>
                <span className="font-mono text-[10px] uppercase tracking-[0.12em] text-white/30 light:text-black/40">
                  {sortedSites.length} of {sites.length}
                </span>
              </div>

              {sortedSites.length === 0 ? (
                <div className="flex min-h-64 flex-col items-center justify-center text-center">
                  <Iconify.Icon
                    icon="lucide:search-x"
                    className="size-6 text-white/25 light:text-black/30"
                  />
                  <p className="mt-3 text-sm font-medium text-white/70 light:text-black/70">
                    No sites match these filters
                  </p>
                  <button
                    type="button"
                    onClick={() => {
                      setSearch('')
                      setStatus('all')
                    }}
                    className="mt-1 text-xs text-brand-secondary-300 hover:text-brand-secondary-200 light:text-brand-secondary-700"
                  >
                    Clear filters
                  </button>
                </div>
              ) : (
                <div className="mt-4 grid gap-3 md:grid-cols-2 2xl:grid-cols-3">
                  {sortedSites.map((site) => (
                    <SiteProjectCard key={site.id || site.slug} site={site} />
                  ))}
                </div>
              )}
            </section>
          </>
        )}
      </main>
    </div>
  )
}
