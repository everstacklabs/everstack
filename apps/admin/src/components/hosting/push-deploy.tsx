import { useEffect, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Switch } from '@everstack/ui/components'
import { releaseKind } from '@/components/deployments/sandbox/deployments/release-model'
import { useActors } from '@/components/deployments/sandbox/deployments/use-deployments'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { ProjectError } from '@/server/hosting-projects'
import { readPushSettings, savePushSettings, type PushApproval, type PushSettings } from '@/server/hosting-push'
import type { AppDetail } from './app-detail'
import type { ProjectService } from './project-navigation'
import { ApprovePush } from './push-approval'
import { excerpt, releaseAge } from './release-summary'
import type { Row } from './service-settings'
import { useProjectChange, useRefreshProduction } from './use-projects'

const label = 'Deploy on push'
export const webOnlyPush: Row = {
  label, field: <button type="button" className="hosting-control" disabled>Web apps only for now</button>,
}

function outcome(settings: PushSettings) {
  const event = settings.events?.[0]
  if (!event) return 'No pushes recorded'
  const words = event.transition.replaceAll('_', ' ')
  const reason = event.reason?.replaceAll('_', ' ')
  return [words.charAt(0).toUpperCase() + words.slice(1), reason && reason !== words && reason,
    event.sha?.slice(0, 7), releaseAge(event.at)].filter(Boolean).join(' · ')
}

export function usePushDeployRow(service: ProjectService, detail: AppDetail): Row {
  const { environment, item } = service
  const { current, node, app } = detail
  const key = useHostingKey()
  const { isAtLeast } = usePermissions()
  const client = useQueryClient()
  const change = useProjectChange()
  const refresh = useRefreshProduction(environment.project.slug)
  const trigger = useRef<HTMLButtonElement>(null)
  const [review, setReview] = useState<PushSettings>()
  const [stale, setStale] = useState(false)
  const target = {
    gateway: key[0], organization: key[1], sandbox: node.id, instance: detail.machine.tenantId || key[1] || undefined,
    project: environment.project.id, environment: environment.id, active: app.active_release ?? '',
  }
  const web = !node.worker && item.kind === 'app' && (!current || releaseKind(current) === 'github')
  // The serving release can be older than the first page of history.
  const live = web && app.published && !!target.active && (!current || current.state === 'live')
  const queryKey = ['hosting-push-deploy', target, key[2], item.id]
  const query = useQuery({
    queryKey, enabled: live, gcTime: 0, retry: false,
    queryFn: async ({ signal }) => {
      try {
        return await readPushSettings(target, signal)
      } catch (error) {
        if (signal.aborted || !(error instanceof ProjectError) || error.reason !== 'changed') throw error
        setStale(true)
        detail.history.refetch()
        refresh()
        return readPushSettings(target, signal)
      }
    },
    refetchOnWindowFocus: !review && !change.busy,
    refetchInterval: ({ state }) => state.data && !review && !change.busy ? 30_000 : false,
  })
  const settings = query.isSuccess ? query.data : null
  const actor = useActors(!!settings?.enabled_by && settings.enabled_by !== key[2] && detail.data.access.workspace)
  const approver = actor(settings?.enabled_by)
  const allowed = live && isAtLeast('admin') && detail.edit && service.caps.production && settings?.can_edit
  const rule = !allowed ? 'Push deployments require an owner or admin.'
    : !settings?.enabled && app.pending_release ? 'Wait for the current deployment to finish.' : undefined
  // A release change or permission refresh invalidates the entire review,
  // including the selected repository and the user's confirmation.
  const reviewing = review && review === settings && !rule
  useEffect(() => {
    if (review && !reviewing) {
      setReview(undefined)
      if (!change.busy) setStale(true)
    }
  }, [review, reviewing, change.busy])

  if (!web) return webOnlyPush
  if (!live) return { label, detail: 'Turn on after the first deploy', field: <Switch className="push-switch" aria-label={label} disabled /> }
  if (query.isPending) return { label, field: <span className="hd-meta" role="status">Checking push settings…</span> }
  if (query.isError) return {
    label, notice: <span role="alert">{query.error instanceof ProjectError ? query.error.message : 'Couldn’t load push settings.'}</span>,
    field: <button type="button" className="hosting-control" disabled={query.isFetching}
      onClick={() => { change.clear(); detail.history.refetch(); void query.refetch() }}>Try again</button>,
  }
  if (!settings) return { label, detail: 'Start a release for every push to this branch.', soon: true }

  const save = (approval?: PushApproval) => {
    if (rule || change.busy || (approval ? !reviewing : !settings.enabled)) return
    void change.run(async (signal) => {
      try {
        await client.cancelQueries({ queryKey, exact: true })
        signal.throwIfAborted()
        const saved = await savePushSettings(target, signal, settings, approval)
        signal.throwIfAborted()
        client.setQueryData(queryKey, saved)
        if (!saved) {
          detail.history.refetch()
          void query.refetch()
        }
      } catch (error) {
        if (!signal.aborted) {
          // Never retry a write. Even a network failure can follow a commit.
          void query.refetch()
          if (error instanceof ProjectError && error.reason === 'changed') {
            detail.history.refetch()
            refresh()
          }
        }
        throw error
      } finally {
        if (!signal.aborted) setReview(undefined)
      }
    })
  }
  const title = 'Deploy again on every push' + (settings.branch ? ' to ' + settings.branch : '')
  return {
    label, rule, detail: title + '.',
    notice: <>
      <span className="block">
        {approver && <>{settings.enabled ? 'Approved by ' : 'Last approved by '}{approver.you ? 'you' : excerpt(approver.name)} · </>}
        <span className="sr-only">Last outcome · </span>{outcome(settings)}
      </span>
      {(change.error || stale) && <span className="block text-danger" role="alert">
        {change.error?.message ?? 'Push settings changed. Review them again.'}
      </span>}
    </>,
    field: <>
      <label className="service-value push-control">
        <span className="hd-meta" role="status">{change.busy ? 'Saving…' : settings.enabled ? 'On' : 'Off'}</span>
        <Switch ref={trigger} className="push-switch" aria-label={title} checked={settings.enabled}
          disabled={!!rule || change.busy || query.isFetching} title={rule} aria-description={rule}
          onCheckedChange={(enable) => {
            change.clear()
            setStale(false)
            if (enable) setReview(settings)
            else save()
          }} />
      </label>
      {reviewing && <ApprovePush settings={review} service={service} app={app} trigger={trigger}
        busy={change.busy} onClose={() => setReview(undefined)} onApprove={save} />}
    </>,
  }
}
