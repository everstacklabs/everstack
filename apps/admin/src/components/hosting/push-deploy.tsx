import { replayBlock } from '@/lib/replay-privacy'
import { useEffect, useRef, useState } from 'react'
import { useQueryClient } from '@tanstack/react-query'
import { Switch } from '@everstack/ui/components'
import { useActors } from '@/components/deployments/sandbox/deployments/use-deployments'
import { usePermissions } from '@/hooks/auth/use-permissions'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { ProjectError } from '@/server/hosting-projects'
import { savePushSettings, type PushApproval, type PushSettings } from '@/server/hosting-push'
import type { AppDetail } from './app-detail'
import { ProjectForm } from './project-forms'
import type { ProjectService } from './project-navigation'
import { pushDescription } from './push-activity'
import { ApprovePush } from './push-approval'
import { excerpt, releaseAge } from './release-summary'
import type { Row } from './service-settings'
import { useProjectChange } from './use-projects'
import { usePushSettings } from './use-push-settings'

const label = 'Deploy on push'
export const webOnlyPush: Row = {
  label, field: <button type="button" className="hosting-control" disabled>Web apps only for now</button>,
}

function outcome(settings: PushSettings) {
  const event = settings.events?.[0]
  if (!event) return 'No pushes recorded'
  return [pushDescription(event.transition, event.reason, event.attempt), event.sha?.slice(0, 8), releaseAge(event.at)]
    .filter(Boolean).join(' · ')
}

// Outcomes can change while an operator is reading the dialog. Only keep
// consent if the reviewed binding and serving configuration are unchanged.
function sameReview(before: PushSettings, now: PushSettings) {
  return before.revision === now.revision && before.enabled === now.enabled && before.placement_id === now.placement_id &&
    before.active_release_id === now.active_release_id && before.settings_digest === now.settings_digest &&
    before.installation_id === now.installation_id && before.repository_id === now.repository_id &&
    before.full_name === now.full_name && before.branch === now.branch && before.port === now.port && before.other_port === now.other_port
}

type Review = { settings: PushSettings; disable: boolean }

export function usePushDeployRow(service: ProjectService, detail: AppDetail): Row {
  const key = useHostingKey()
  const { isAtLeast } = usePermissions()
  const client = useQueryClient()
  const change = useProjectChange()
  const trigger = useRef<HTMLButtonElement>(null)
  const replace = useRef<HTMLButtonElement>(null)
  const [review, setReview] = useState<Review>()
  const { settings, web, live, enabled, query, queryKey, target, refresh, stale, setStale } = usePushSettings(detail, service, change.busy)
  const actor = useActors(!!settings?.enabled_by && settings.enabled_by !== key[2] && detail.data.access.workspace)
  const approver = actor(settings?.enabled_by)
  const allowed = isAtLeast('admin') && detail.edit && service.caps.production && settings?.can_edit
  const pending = !!detail.app.pending_release
  const rule = !allowed ? 'Push deployments require an owner or admin.'
    : !settings?.enabled && pending ? 'Wait for the current deployment to finish.' : undefined
  const reviewing = review && settings && !rule && (review.disable || !pending) && sameReview(review.settings, settings)
  useEffect(() => {
    if (review && !reviewing) {
      setReview(undefined)
      if (!change.busy) setStale(true)
    }
  }, [review, reviewing, change.busy, setStale])

  if (!web) return webOnlyPush
  if (!live) return { label, detail: 'Turn on after the first deploy', field: <Switch className="push-switch" aria-label={label} disabled /> }
  const soon = { label, detail: 'Start a release for every push to this branch.', soon: true }
  if (!enabled) return soon
  if (query.isPending) return { label, field: <span className="hd-meta" role="status">Checking push settings…</span> }
  if (query.isError) return {
    label, notice: <span role="alert">{query.error instanceof ProjectError ? query.error.message : 'Couldn’t load push settings.'}</span>,
    field: <button type="button" className="hosting-control" disabled={query.isFetching}
      onClick={() => { change.clear(); detail.history.refetch(); void query.refetch() }}>Try again</button>,
  }
  if (!settings) return soon

  const open = (disable: boolean) => {
    change.clear()
    setStale(false)
    setReview({ settings, disable })
  }
  const save = (approval?: PushApproval) => {
    if (!reviewing || !review || change.busy) return
    if (review.disable ? approval !== undefined : approval === undefined) return
    void change.run(async (signal) => {
      try {
        await client.cancelQueries({ queryKey, exact: true })
        signal.throwIfAborted()
        const saved = await savePushSettings(target, signal, review.settings, approval)
        signal.throwIfAborted()
        setReview(undefined)
        client.setQueryData(queryKey, saved)
        refresh()
        if (!saved) {
          detail.history.refetch()
          void query.refetch()
        }
      } catch (error) {
        if (!signal.aborted) {
          // Never retry a write. Even a network failure can follow a commit.
          setReview(undefined)
          void query.refetch()
          if (error instanceof ProjectError && (error.reason === 'changed' || error.reason === 'missing')) {
            detail.history.refetch()
            refresh()
          }
        }
        throw error
      }
    })
  }
  const title = 'Deploy again on every push' + (settings.branch ? ' to ' + settings.branch : '')
  const disabled = change.busy || query.isFetching
  return {
    label, rule, detail: title + '.',
    notice: <>
      <span className="block">
        {approver && <>{settings.enabled ? 'Approved by ' : 'Last approved by '}{approver.you ? 'you' : excerpt(approver.name)} · </>}
        {settings.enabled_at && <time dateTime={settings.enabled_at} {...replayBlock} title={new Date(settings.enabled_at).toLocaleString()}>
          {releaseAge(settings.enabled_at)} · </time>}
        <span className="sr-only">Last outcome · </span>{outcome(settings)}
      </span>
      {(change.error || stale) && <span className="block text-danger" role="alert">
        {change.error?.message ?? 'Push settings changed. Review them again.'}
      </span>}
    </>,
    field: <>
      <div className="service-value">
        {settings.enabled && allowed && <button type="button" ref={replace} className="hosting-control"
          disabled={pending || disabled} title={pending ? 'Wait for the current deployment to finish.' : undefined}
          onClick={() => open(false)}>Review settings</button>}
        <label className="service-value push-control">
          <span className="hd-meta" role="status">{change.busy ? 'Saving…' : settings.enabled ? 'On' : 'Off'}</span>
          <Switch ref={trigger} className="push-switch" aria-label={title} checked={settings.enabled}
            disabled={!!rule || disabled} title={rule} aria-description={rule}
            onCheckedChange={(enable) => open(!enable)} />
        </label>
      </div>
      {reviewing && review && (review.disable ? (
        <ProjectForm title="Turn off deploys on push?" trigger={trigger} busy={change.busy} onClose={() => setReview(undefined)}
          description="The current release stays live. Waiting runs are discarded. A push deployment in progress cannot go live."
          submit="Turn off" onSubmit={() => save()}>
          <p className="break-all">{review.settings.full_name} · {review.settings.branch}</p>
        </ProjectForm>
      ) : (
        <ApprovePush settings={review.settings} service={service} app={detail.app} trigger={settings.enabled ? replace : trigger}
          privateRepos={detail.capabilities.privateRepoDeploy} busy={change.busy} onClose={() => setReview(undefined)} onApprove={save} />
      ))}
    </>,
  }
}
