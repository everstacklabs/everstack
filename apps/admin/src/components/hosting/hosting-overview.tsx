import { useEffect } from 'react'
import { Box, ChevronLeft, ChevronRight, CloudOff, Lock, RefreshCw, TriangleAlert } from 'lucide-react'
import { Button } from '@everstack/ui/components'
import { sandboxTitle } from '@/components/deployments/sandbox/sandbox-model'
import { ListEmpty } from '@/components/layout/shell/list-empty'
import { ListError } from '@/components/layout/shell/list-error'
import { PageSummary } from '@/components/layout/shell/page-summary'
import { PageToolbar } from '@/components/layout/shell/page-toolbar'
import { QuietIconButton } from '@/components/layout/shell/toolbar-controls'
import { AddMenu } from './add-menu'
import { HostingMap } from './hosting-map'
import { HostingSkeleton } from './hosting-skeleton'
import { NeedsAttention, SummaryStrip } from './hosting-summary'
import { PAGE_SIZE, useHostingMap } from './use-hosting-map'

type Overview = ReturnType<typeof useHostingMap>

// ListError logs its error object. Gateway bodies may contain customer data.
const unavailable = new Error('Hosting overview unavailable')

function Resources({ data }: { data: Overview }) {
  const { map, access, problems, sitesOff, appsOff } = data
  if (data.loading) return <HostingSkeleton />
  if (data.accessError) {
    return <ListError title="Couldn’t check your access" error={unavailable} onRetry={data.retryAccess} retrying={data.refreshing} />
  }
  if (!access.sandboxes && !access.sites) {
    return <ListEmpty icon={Lock} title="No hosting access">Ask an admin for permission to read sandboxes or sites.</ListEmpty>
  }

  const empty = !map.cards.length && !map.databases.length && !map.sites.length &&
    !data.databasesPending && !data.sitesPending
  const failures = map.sandboxes.filter((item) => item.failed)
  if (empty && problems.length) {
    return <ListError title="Couldn’t load hosting" error={unavailable} onRetry={data.retryFailed} retrying={data.refreshing} />
  }
  if (empty) {
    if (!access.sandboxes && sitesOff) {
      return <ListEmpty icon={CloudOff} title="Site hosting is off">Ask an admin to enable site hosting for this instance.</ListEmpty>
    }
    return (
      <ListEmpty icon={Box} title="Nothing hosted yet">
        {access.create ? 'Choose Add, then New sandbox to deploy your first app.'
          : access.publish && data.sites ? 'Choose Add, then Publish site to upload your first site.'
          : 'An instance admin can add the first app or site.'}
      </ListEmpty>
    )
  }

  return (
    <>
      <SummaryStrip data={data} />
      {(appsOff || sitesOff) && (
        <PageSummary className="mt-4 flex items-center gap-2 rounded-lg bg-[var(--es-hover)] text-[13px]">
          <CloudOff aria-hidden className="size-4 shrink-0" />
          {appsOff && sitesOff ? 'App and site hosting are off for this instance.'
            : appsOff ? 'App hosting is off for this instance.' : 'Site hosting is off for this instance.'}
        </PageSummary>
      )}
      {(problems.length > 0 || failures.length > 0) && (
        <div role="alert" className="mt-4 flex items-center gap-3 rounded-lg border border-[var(--es-edge)] px-3 py-2 text-[13px]">
          <TriangleAlert aria-hidden className="size-4 shrink-0 text-warning" />
          <div className="min-w-0 flex-1 break-words text-brand-main-200">
            {problems.length > 0 && <p>Couldn’t load {problems.join(' or ')}.</p>}
            {failures.length > 0 && <p>Couldn’t load app status for {failures.map(({ sandbox }) => sandboxTitle(sandbox)).join(', ')}.</p>}
          </div>
          <Button variant="outline" size="sm" onClick={data.retryFailed}>Try again</Button>
        </div>
      )}
      <div className="mt-5">
        <HostingMap map={map} databasesPending={data.databasesPending} sitesPending={data.sitesPending} />
      </div>
      <NeedsAttention map={map} />
    </>
  )
}

export function HostingOverview({ page, onPage }: { page: number; onPage: (page: number) => void }) {
  const data = useHostingMap(page)
  const { access, total, loading, refreshing } = data
  const readable = access.sandboxes || access.sites
  const pages = total === undefined ? undefined : Math.max(1, Math.ceil(total / PAGE_SIZE))
  useEffect(() => {
    if (pages && page >= pages) onPage(pages - 1)
  }, [page, pages, onPage])

  return (
    <>
      <PageToolbar>
        <div className="flex w-full min-w-0 items-center gap-2 px-0.5 py-2 md:px-2 md:py-2.5">
          <h1 className="mr-auto text-lg font-semibold tracking-tight text-brand-main-50 md:text-xl">Overview</h1>
          {!loading && readable && !access.create && !access.deploy && !access.publish && (
            <span className="flex items-center gap-1.5 text-xs whitespace-nowrap text-brand-main-400">
              <Lock aria-hidden className="size-3.5" />Read only
            </span>
          )}
          {readable && (
            <QuietIconButton label="Refresh map" disabled={refreshing} onClick={data.refresh}
              icon={<RefreshCw aria-hidden className="size-3.5" />} />
          )}
          {!loading && !data.accessError && <AddMenu access={access} sites={data.sites} targets={data.targets} catalog={data.catalog} />}
        </div>
      </PageToolbar>
      <div className="w-full px-4 pt-5 pb-10 md:px-6">
        {pages && pages > 1 && total !== undefined && (
          <nav aria-label="Sandbox pages" className="mb-3 flex items-center justify-end gap-1 text-xs text-brand-main-300 tabular-nums">
            <span className="mr-auto">Sandboxes {page * PAGE_SIZE + 1} to {Math.min((page + 1) * PAGE_SIZE, total)} of {total}</span>
            <QuietIconButton label="Previous page" disabled={!page} icon={<ChevronLeft aria-hidden className="size-4" />} onClick={() => onPage(page - 1)} />
            <span>{page + 1} / {pages}</span>
            <QuietIconButton label="Next page" disabled={page + 1 >= pages} icon={<ChevronRight aria-hidden className="size-4" />} onClick={() => onPage(page + 1)} />
          </nav>
        )}
        <Resources data={data} />
      </div>
    </>
  )
}
