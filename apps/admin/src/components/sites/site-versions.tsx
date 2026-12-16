import { ListEmpty } from '@/components/layout/shell/list-empty'
import { History } from 'lucide-react'
import { useState } from 'react'
import { useInfiniteQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { ui } from '@everstack/ui'
import { SkelLine } from '@everstack/ui/rows'
import { sitesKey } from '@/hooks/sites/use-sites'
import { usePermissions } from '@/hooks/auth/use-permissions'
import {
  listSiteVersions,
  restoreSiteVersion,
  deleteSiteVersion,
  type Site,
} from '@/server/sites'
import { formatBytes } from '@/utils/trace-formatters'

const { Button, Dialog, DialogTitle, DialogContent, DialogDescription } = ui
type Change = { kind: 'restore' | 'delete'; version: number; current: number }

const versionList =
  'divide-y divide-brand-main-600 rounded border border-brand-main-600'

function LoadingVersions() {
  return (
    <div role="status" aria-label="Loading deployments" className={versionList}>
      {['w-56', 'w-48', 'w-52'].map((width) => (
        <div key={width} className="flex h-18 flex-col justify-center gap-3 px-4">
          <SkelLine className="w-20" />
          <SkelLine className={width + ' max-w-full opacity-60'} />
        </div>
      ))}
    </div>
  )
}

function HistoryHeader({ onRefresh }: { onRefresh?: () => void }) {
  return (
    <div className="flex items-center justify-between gap-2">
      <div>
        <h2 className="text-sm font-medium">Deployment history</h2>
        <p className="mt-1 text-xs text-brand-main-300">
          Previous builds use storage until you delete them. Restoring a build keeps
          your domain, routing and indexing settings.
        </p>
      </div>
      <Button size="sm" variant="outline" onClick={onRefresh} disabled={!onRefresh}>
        Refresh
      </Button>
    </div>
  )
}

export function SiteVersions({ site }: { site?: Site }) {
  if (!site) {
    return (
      <div className="mx-auto max-w-5xl space-y-4 p-5">
        <HistoryHeader />
        <LoadingVersions />
      </div>
    )
  }
  return <VersionHistory site={site} />
}

function VersionHistory({ site }: { site: Site }) {
  const { can } = usePermissions()
  const cache = useQueryClient()
  const [choice, choose] = useState<Change>()
  const [message, report] = useState('')
  const key = sitesKey()
  const history = useInfiniteQuery({
    queryKey: [...key, 'versions', site.slug],
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) =>
      listSiteVersions(site.slug, pageParam, signal),
    networkMode: 'always',
    retry: false,
    getNextPageParam: (page) => page.next || undefined,
    refetchInterval: (q) =>
      q.state.data?.pages.some((p) => p.versions.some((v) => v.deleting))
        ? 30000
        : false,
  })
  const current = history.data?.pages[0]?.current ?? site.currentVersion
  const versions = history.data?.pages.flatMap((p) => p.versions) ?? []
  const update = useMutation({
    mutationFn: async ({ kind, version, current }: Change) => {
      if (kind === 'restore') return restoreSiteVersion(site.slug, version, current)
      await deleteSiteVersion(site.slug, version)
    },
    onSuccess: async (restored, { version }) => {
      if (restored) cache.setQueryData([...key, 'detail', site.slug], restored)
      report(
        restored
          ? 'Version ' + version + ' is live.'
          : 'Version ' + version + ' is queued for deletion.',
      )
      choose(undefined)
      await cache.invalidateQueries({ queryKey: key })
    },
    onError: () => {
      void history.refetch()
    },
  })
  function select(kind: Change['kind'], version: number) {
    report('')
    update.reset()
    choose({ kind, version, current })
  }
  const restore = choice?.kind === 'restore'
  return (
    <div className="mx-auto max-w-5xl space-y-4 p-5">
      <HistoryHeader
        onRefresh={history.isFetching ? undefined : () => void history.refetch()}
      />
      {message && (
        <p role="status" className="text-sm">
          {message}
        </p>
      )}
      {history.isPending && <LoadingVersions />}
      {history.error && (
        <p role="alert" className="text-sm text-danger">
          {history.error.message}
        </p>
      )}
      {history.isSuccess && !versions.length && (
        <ListEmpty compact icon={History} title="No published versions">
          Publish this site to start its version history.
        </ListEmpty>
      )}
      {!!versions.length && (
        <ul className={versionList}>
          {versions.map((v) => (
            <li
              key={v.version}
              className="flex flex-wrap items-center justify-between gap-3 p-4 text-sm"
            >
              <div>
                <div className="flex items-center gap-3">
                  <strong>Version {v.version}</strong>
                  {current === v.version ? (
                    <span className="text-xs text-success-solid">
                      {site.status === 'active' ? 'Live' : 'Current'}
                    </span>
                  ) : v.deleting ? (
                    <span className="text-xs text-brand-main-300">
                      Deletion pending
                    </span>
                  ) : null}
                </div>
                <div className="mt-1 text-xs text-brand-main-300">
                  {v.created?.toLocaleString()} · {v.files}{' '}
                  {v.files === 1 ? 'file' : 'files'} · {formatBytes(v.bytes)}
                </div>
              </div>
              {site.status === 'active' && current !== v.version && !v.deleting && (
                <div className="flex gap-2">
                  {can('resource:edit') && (
                    <Button
                      variant="outline"
                      size="sm"
                      disabled={update.isPending}
                      onClick={() => select('restore', v.version)}
                    >
                      Restore
                    </Button>
                  )}
                  {can('resource:delete') && (
                    <Button
                      variant="ghost"
                      size="sm"
                      disabled={update.isPending}
                      onClick={() => select('delete', v.version)}
                    >
                      Delete
                    </Button>
                  )}
                </div>
              )}
            </li>
          ))}
        </ul>
      )}
      {history.hasNextPage && (
        <Button
          disabled={history.isFetching}
          variant="outline"
          onClick={() => void history.fetchNextPage()}
        >
          Load older versions
        </Button>
      )}
      <Dialog
        open={!!choice}
        onOpenChange={(open) => {
          if (!open && !update.isPending) choose(undefined)
        }}
      >
        <DialogContent>
          <DialogTitle>
            {restore ? 'Restore' : 'Delete'} version {choice?.version}?
          </DialogTitle>
          <DialogDescription>
            {restore
              ? 'After verification, this build will replace version ' +
                choice?.current +
                ' at ' +
                site.url +
                '. Pending uploads will be superseded. You can switch back later.'
              : 'This version cannot be restored once deletion is requested. Storage is released after cleanup. Your live version will stay online.'}
          </DialogDescription>
          {update.error && (
            <p role="alert" className="text-sm text-danger">
              {update.error.message}
            </p>
          )}
          <div className="flex justify-end gap-2">
            <Button
              variant="outline"
              disabled={update.isPending}
              onClick={() => choose(undefined)}
            >
              Cancel
            </Button>
            <Button
              disabled={update.isPending || current !== choice?.current}
              onClick={() => choice && update.mutate(choice)}
            >
              {update.isPending
                ? restore
                  ? 'Verifying…'
                  : 'Deleting…'
                : restore
                  ? 'Restore version'
                  : 'Delete version'}
            </Button>
          </div>
          {choice && current !== choice.current && (
            <p role="alert">
              The live version changed. Close this dialog and review the latest
              deployment.
            </p>
          )}
        </DialogContent>
      </Dialog>
    </div>
  )
}
