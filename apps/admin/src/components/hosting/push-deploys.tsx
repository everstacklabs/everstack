import { useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { BranchPicker, RepositoryPicker, type PickedRepository } from '@/components/github/repository-field'
import { useHostingKey } from '@/components/layout/shell/hosting-scope'
import { replayBlock } from '@/lib/replay-privacy'
import { changePushDeploy, readPushDeploy, type Approval, type PushSettings } from '@/server/hosting-push'
import type { AppDetail } from './app-detail'
import { ProjectForm } from './project-forms'
import { pushDescription } from './push-activity'
import { useProjectChange } from './use-projects'

const portAllowed = (port: number, current: number) =>
  Number.isInteger(port) && port >= 1024 && port <= 65535 && port !== 8080 && port !== current

function Review({ id, settings, disabling, onClose, onSaved }: {
  id: string; settings: PushSettings; disabling: boolean; onClose: () => void; onSaved: () => void
}) {
  const [picked, setPicked] = useState<PickedRepository>()
  const [branch, setBranch] = useState(settings.branch)
  const [port, setPort] = useState(String(settings.other_port || (settings.port === 65535 ? 65534 : settings.port === 8079 ? 8081 : settings.port + 1)))
  const [confirmed, setConfirmed] = useState(false)
  const { run, busy, error, clear } = useProjectChange()
  const reset = () => { setConfirmed(false); clear() }
  const save = (choice: Approval | null) => void run(async (signal) => {
    await changePushDeploy(id, settings, choice, signal)
    if (!signal.aborted) onSaved()
  })
  if (disabling) return (
    <ProjectForm title="Stop automatic deployments?" description={
      <>The live release stays up. Waiting runs are discarded. A build in progress cannot go live.</>
    } busy={busy} error={error} onClose={onClose} submit="Turn off" onSubmit={() => save(null)}>
      <p className="break-all">{settings.full_name} · {settings.branch}</p>
    </ProjectForm>
  )

  const installation = picked?.identity?.installation ?? settings.installation_id
  const repository = picked?.identity?.repository ?? settings.repository_id
  const name = picked?.fullName ?? (repository ? settings.full_name : '')
  const validPort = portAllowed(Number(port), settings.port)
  const valid = installation && repository && branch && validPort && confirmed
  return (
    <ProjectForm title="Review automatic deployments" busy={busy} onClose={onClose} error={error}
      description="The current release stays live. Deployments start with the next change to this branch."
      submit="Approve deployments" disabled={!valid}
      onSubmit={() => {
        if (valid && installation && repository) save({ installation, repository, branch, port: Number(port) })
      }}>
      <div className="grid gap-1">
        <strong>{settings.project_name} / Production / {settings.app_name}</strong>
        <span className="break-all text-xs text-brand-main-300">Instance {settings.instance_id}</span>
        <span className="break-all text-xs text-brand-main-300">Placement {settings.placement_id}</span>
      </div>
      <div className="grid gap-1.5">
        <span>GitHub repository</span>
        <RepositoryPicker includeIdentity value={name} installationId={Number(installation ?? 0)}
          placeholder={'Choose ' + settings.full_name} disabled={busy}
          onChange={(repo) => {
            setPicked(repo)
            setBranch(repo.fullName === settings.full_name && settings.branch ? settings.branch : repo.defaultBranch)
            reset()
          }} />
        {repository && <span className="text-xs text-brand-main-300">Repository {repository} · Installation {installation}</span>}
      </div>
      {name && <div className="grid gap-1.5">
        <span>Branch</span>
        <BranchPicker repo={name} installationId={Number(installation)} value={branch} defaultBranch={picked?.defaultBranch}
          disabled={busy} onChange={(next) => { setBranch(next || picked?.defaultBranch || settings.branch); reset() }} />
      </div>}
      <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-1 rounded-lg border border-[var(--es-edge)] p-3 text-xs">
        <dt>Build</dt><dd><code>{settings.build || 'No build command'}</code></dd>
        <dt>Start</dt><dd><code>{settings.start}</code></dd>
        <dt>Variables</dt><dd>{settings.variable_names?.join(', ') || 'None'}</dd>
        <dt>Services</dt><dd>{settings.service_ids?.join(', ') || 'None'}</dd>
        <dt>Live port</dt><dd>{settings.port}</dd>
      </dl>
      <label className="grid gap-1.5">
        Second port
        <input className="project-field" inputMode="numeric" value={port} aria-invalid={!validPort} disabled={busy}
          onChange={(event) => { setPort(event.target.value.replace(/\D/g, '').slice(0, 5)); reset() }} />
        <span className="text-xs text-brand-main-300">{validPort
          ? 'Releases alternate between these ports. The app must listen on PORT.'
          : 'Choose a different unused port from 1024 to 65535, excluding 8080.'}</span>
      </label>
      <label className="flex items-start gap-2 leading-5">
        <input type="checkbox" className="mt-1 shrink-0" checked={confirmed} disabled={busy || !repository || !branch || !validPort}
          onChange={(event) => setConfirmed(event.target.checked)} />
        <span>I approve future Production deployments from this branch. Anyone who can update it can run code with this app's credentials. This includes force pushes and branch recreation.</span>
      </label>
    </ProjectForm>
  )
}

export function PushDeploys({ detail, actor }: {
  detail: AppDetail
  actor?: (id: string) => { name: string } | undefined
}) {
  const { node, app, history } = detail
  const key = useHostingKey()
  const client = useQueryClient()
  const queryKey = ['hosting-push', ...key, node.id, app.active_release]
  const query = useQuery({
    queryKey, queryFn: ({ signal }) => readPushDeploy(node.id, signal),
    retry: false, gcTime: 0, refetchInterval: 15_000, refetchOnMount: 'always',
  })
  const [review, setReview] = useState<{ settings: PushSettings; disabling: boolean }>()
  if (query.isError) return (
    <div className="hd-meta flex items-center gap-3 py-3" role="alert">
      Couldn’t check automatic deployments.
      <button type="button" className="hosting-control" onClick={() => void query.refetch()}>Retry</button>
    </div>
  )
  const settings = query.data
  if (!settings || settings.active_release_id !== app.active_release) return null
  const edit = settings.can_edit && detail.edit
  const enabled = settings.enabled
  const seen = new Set<string>()
  const outcomes = settings.events?.filter((event) => {
    if (!event.run_id) return false
    if (seen.has(event.run_id)) return false
    seen.add(event.run_id)
    return true
  }).slice(0, 4)
  const changed = review && (review.settings.revision !== settings.revision ||
    review.settings.settings_digest !== settings.settings_digest || review.settings.placement_id !== settings.placement_id)
  const saved = () => {
    setReview(undefined)
    void client.invalidateQueries({ queryKey })
    void client.invalidateQueries({ queryKey: ['hosting-production', ...key] })
  }
  const latest = settings.events?.[0]
  return (
    <div className="hd-box my-3 px-3.5 py-3 text-[13px]" {...replayBlock}>
      <div className="flex flex-wrap items-center justify-between gap-3">
        <label className="flex min-w-0 items-center gap-2 break-all text-brand-main-100">
          <input type="checkbox" checked={enabled} disabled={!edit || (!enabled && !!app.pending_release)}
            onChange={() => setReview({ settings, disabling: enabled })} />
          <span>Deploy again on every push to <bdi className="font-mono">{settings.branch || 'the selected branch'}</bdi></span>
        </label>
        {enabled && edit && <button className="hosting-control" type="button" disabled={!!app.pending_release}
          onClick={() => setReview({ settings, disabling: false })}>Review settings</button>}
      </div>
      <div className="hd-meta mt-1 break-all">
        {settings.full_name} · Serving release {settings.active_release_id.slice(0, 8)}
        {enabled && settings.enabled_at && <> · Approved {new Date(settings.enabled_at).toLocaleString()}</>}
        {enabled && settings.enabled_by && <> by {actor?.(settings.enabled_by)?.name || settings.enabled_by}</>}
        {!edit && <> · An owner or admin can manage this setting.</>}
        {latest && !latest.run_id && latest.reason && <p role="status">{pushDescription(latest.transition, latest.reason)}</p>}
      </div>
      {!!outcomes?.length && <ol className="mt-3" aria-label="GitHub deployments">
        {outcomes.map((item) => (
          <li key={item.run_id} className="flex flex-wrap items-center gap-2 border-t border-[var(--es-edge)] py-2 last:pb-0">
            <code className="min-w-0 break-all text-xs">{item.branch} · {item.sha?.slice(0, 8)}</code>
            <span className="hd-meta">{pushDescription(item.transition, item.reason, item.attempt)}</span>
            {item.release_id && history.releases.some((r) => r.id === item.release_id) &&
              <Link to="/hosting/apps/$sandboxId/releases/$releaseId" state
                params={{ sandboxId: node.id, releaseId: item.release_id }} className="hd-link ml-auto">Details and logs</Link>}
          </li>
        ))}
      </ol>}
      {edit && review && !changed && <Review id={node.id} settings={review.settings} disabling={review.disabling}
        onClose={() => setReview(undefined)} onSaved={saved} />}
      {changed && <p role="alert" className="mt-2">Settings changed. Review the latest release before approving.</p>}
    </div>
  )
}
